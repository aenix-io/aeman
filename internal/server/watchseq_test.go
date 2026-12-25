package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/aenix-io/aeman/pkg/board"
)

// A tab is spared its own echo, so nothing on its watch says where in the
// stream its write stands: a frame built before the write may reach it after
// the write's answer, on another connection, and put the card back (reported
// 2026-12-25). Every frame therefore carries the board's sequence number it
// was built at, and a write's answer the number of the last change that tab
// made: a frame numbered below it does not hold the write.

func readSeq(t *testing.T, sub *subscription) int64 {
	t.Helper()
	select {
	case data := <-sub.ch:
		var f struct {
			Seq int64 `json:"seq"`
		}
		if err := json.Unmarshal(data, &f); err != nil {
			t.Fatal(err)
		}
		return f.Seq
	default:
		t.Fatal("no frame")
		return 0
	}
}

func move(e *boardEntry, origin, id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.board.Cards = moveCardAfter(e.board.Cards, id, "")
	e.orderingChanged(origin)
}

func TestAFrameBuiltBeforeATabsWriteIsNumberedBelowItAndOneBuiltAfterIsNot(t *testing.T) {
	store := newBoardStore()
	e := seedEntry(store, "k", watchBoard())
	sub, cancel := store.subscribe("k", "me", nil, map[string]bool{"ordering": true})
	defer cancel()

	move(e, "agent", "c2")
	move(e, "me", "c1")
	wrote := store.wroteSeq("me")
	move(e, "agent", "c2")

	before, after := readSeq(t, sub), readSeq(t, sub)
	if before <= 0 || before >= wrote {
		t.Errorf("the frame built before the write: seq %d, the write %d", before, wrote)
	}
	if after < wrote {
		t.Errorf("the frame built after the write: seq %d, the write %d", after, wrote)
	}
}

// A cascade of a tab's own write is sent to it (it holds no copy of those
// cards) and holds the write: it must not read as older than it.
func TestTheCascadeOfATabsOwnWriteIsNotOlderThanTheWrite(t *testing.T) {
	store := newBoardStore()
	e := seedEntry(store, "k", hierarchyWatchBoard(time.Now().Format("2006-01-02")))
	sub, cancel := store.subscribe("k", "me", nil, map[string]bool{"cards": true})
	defer cancel()
	e.mu.Lock()
	c, _ := board.Find(e.board, "c1")
	c.Parent = "epic"
	e.upsertCard(c)
	e.cardChanged("me", c, "MODIFIED")
	e.mu.Unlock()
	if got, wrote := readSeq(t, sub), store.wroteSeq("me"); got < wrote {
		t.Fatalf("the epic's frame: seq %d, the write %d", got, wrote)
	}
}

// The numbers go on over a restart: a tab that reconnects compares the new
// server's frames with a write the old one answered.
func TestTheNumbersOfANewServerFollowThoseOfTheOldOne(t *testing.T) {
	old := newBoardStore()
	e := seedEntry(old, "k", watchBoard())
	_, cancel := old.subscribe("k", "me", nil, map[string]bool{"ordering": true})
	defer cancel()
	move(e, "me", "c2")

	fresh := newBoardStore()
	f := seedEntry(fresh, "k", watchBoard())
	sub, cancel2 := fresh.subscribe("k", "me", nil, map[string]bool{"ordering": true})
	defer cancel2()
	move(f, "agent", "c2")
	if got := readSeq(t, sub); got <= old.wroteSeq("me") {
		t.Fatalf("seq %d after a restart, the write before it %d", got, old.wroteSeq("me"))
	}
}

func TestAWritesAnswerSaysWhereItStandsAndAReadsDoesNot(t *testing.T) {
	store := newBoardStore()
	e := seedEntry(store, "k", watchBoard())
	_, cancel := store.subscribe("k", "me", nil, map[string]bool{"ordering": true})
	defer cancel()
	h := store.writeSeqMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			move(e, r.Header.Get("X-Aeman-Client"), "c2")
		}
		_, _ = w.Write([]byte("{}"))
	}))
	ask := func(method, client string) string {
		req := httptest.NewRequest(method, "/api/v1/cards/c2/actions/move", nil)
		if client != "" {
			req.Header.Set("X-Aeman-Client", client)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Header().Get(writeSeqHeader)
	}
	if got, want := ask(http.MethodPost, "me"), strconv.FormatInt(store.wroteSeq("me"), 10); got != want {
		t.Errorf("a write's answer says %q, want %q", got, want)
	}
	// A client with no watch has no frames to compare it with.
	if got := ask(http.MethodPost, "script"); got != "" {
		t.Errorf("a client with no watch is told %q", got)
	}
	if got := ask(http.MethodPost, ""); got != "" {
		t.Errorf("a nameless client is told %q", got)
	}
	if got := ask(http.MethodGet, "me"); got != "" {
		t.Errorf("a read is told %q", got)
	}
}
