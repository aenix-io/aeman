package server

import (
	"net/http"
	"strconv"
	"time"
)

// WHERE A TAB'S WRITE STANDS IN ITS WATCH (G100). A tab is spared the echo of
// its own write, and the write's answer and the watch are two connections:
// a frame built before the write can arrive after its answer. Applied, it
// put the card just dropped back where it stood, and no echo came to undo
// it. So every frame carries the board's sequence number, and a write's
// answer the number that write took.

// writeSeqHeader is the sequence number of the last change the answered
// client made (X-Aeman-Client), on the answer to a write.
const writeSeqHeader = "X-Aeman-Seq"

// nextSeq is the number after prev. It follows the clock, in microseconds,
// so the numbers go on over a restart; it never repeats or goes back.
func nextSeq(prev int64) int64 {
	return max(prev+1, time.Now().UnixMicro())
}

// changed numbers a change of the cached board made by origin ("": nobody's
// tab). The caller holds e.mu with the cache already updated, and calls it
// before it sends anything about the change.
func (e *boardEntry) changed(origin string) {
	e.seq = nextSeq(e.seq)
	if origin == "" {
		return
	}
	for sub := range e.watchers {
		if sub.clientID == origin {
			sub.wrote = e.seq
		}
	}
}

// wroteSeq is the number of the last change the client made while watching,
// 0 when it made none or watches nothing.
func (s *boardStore) wroteSeq(clientID string) int64 {
	s.mu.Lock()
	entries := make([]*boardEntry, 0, len(s.entries))
	for _, e := range s.entries {
		entries = append(entries, e)
	}
	s.mu.Unlock()
	var out int64
	for _, e := range entries {
		e.mu.Lock()
		for sub := range e.watchers {
			if sub.clientID == clientID {
				out = max(out, sub.wrote)
			}
		}
		e.mu.Unlock()
	}
	return out
}

// writeSeqMiddleware puts writeSeqHeader on the answer to a write.
func (s *boardStore) writeSeqMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Aeman-Client")
		if id == "" || r.Method == http.MethodGet || r.Method == http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(&seqWriter{ResponseWriter: w, seq: func() int64 { return s.wroteSeq(id) }}, r)
	})
}

// seqWriter adds the header as the answer begins: the write is in the cache
// by then.
type seqWriter struct {
	http.ResponseWriter
	seq  func() int64
	sent bool
}

func (w *seqWriter) WriteHeader(code int) {
	if !w.sent {
		w.sent = true
		if n := w.seq(); n > 0 {
			w.Header().Set(writeSeqHeader, strconv.FormatInt(n, 10))
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *seqWriter) Write(b []byte) (int, error) {
	if !w.sent {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the writer underneath.
func (w *seqWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
