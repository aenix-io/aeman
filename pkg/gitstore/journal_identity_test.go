package gitstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-billy/v5/osfs"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/storage/filesystem"

	"github.com/aenix-io/aeman/pkg/board"
)

func bareJournalReorder(t *testing.T, r *Repo, rank string) {
	t.Helper()
	be := NewBackend(r, BackendOptions{Now: func() time.Time { return at("2026-08-02T09:00:00Z") }})
	changes, err := be.Reorder(ctxAs("alice"), board.Board{}, func(board.Board) ([]board.RankChange, error) {
		return []board.RankChange{{ID: "A1", After: rank}}, nil
	})
	if err != nil || len(changes) != 1 {
		t.Fatalf("bare Reorder = %+v, %v; want one rank change", changes, err)
	}
}

func TestJournalIdentityKeepsDistinctBareReordersInTheSameSecond(t *testing.T) {
	ctx := context.Background()
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, _ := journalClone(t, remote, jpath, 0)
	bareJournalReorder(t, r, "a")
	first, err := r.CommitObject(r.Head())
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Push(ctx, remote); err != nil {
		t.Fatal(err)
	}
	bareJournalReorder(t, r, "b")
	j := readJournal(t, jpath)
	if len(j.Commits) != 1 {
		t.Fatalf("journal holds %d commits, want only the second move", len(j.Commits))
	}
	second := j.Commits[0]
	t.Logf("bare Reorder action IDs: %q, %q; same legacy key: %v",
		ParseTrailers(first.Message).ActionID, ParseTrailers(second.Message).ActionID,
		commitKey(first.Author.Email, first.Author.When, first.Message) == second.key())
	if first.Hash.String() == second.Hash {
		t.Fatal("the two rank changes must be distinct commits")
	}

	fresh, _ := journalClone(t, remote, jpath, 0)
	res, err := fresh.ReplayJournal(ctx, remote)
	if err != nil {
		t.Fatal(err)
	}
	if res.Replayed != 1 || res.Dropped != 0 {
		t.Fatalf("replay = %+v; want the second bare move replayed, not mistaken for the first", res)
	}
	if got := mustRead(t, fresh, "cards/a/1/A1.md"); !strings.Contains(got, "rank: b") {
		t.Fatalf("the second move was lost:\n%s", got)
	}
}

func TestJournalIdentityDoesNotReplayBareReorderOverLaterExternalEdit(t *testing.T) {
	ctx := context.Background()
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, dir := journalClone(t, remote, jpath, 0)
	bareJournalReorder(t, r, "a")
	original := r.Head()

	other := cloneFull(t, remote)
	commitFile(t, other, "external progress", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 50\n---\n")
	if err := other.Push(ctx, remote); err != nil {
		t.Fatal(err)
	}
	older := Open(filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault()), Options{Committer: serverID, Dir: dir})
	tip, _, err := older.Fetch(ctx, remote)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := older.Rebase(tip); err != nil || res.Replayed != 1 {
		t.Fatalf("rebase = %+v, %v; want the move replayed", res, err)
	}
	if older.Head() == original {
		t.Fatal("the rollback run must rebase the move under a different hash")
	}
	if err := older.Push(ctx, remote); err != nil {
		t.Fatal(err)
	}
	later := cloneFull(t, remote)
	commitFile(t, later, "external rank", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 50\nrank: c\n---\n")
	if err := later.Push(ctx, remote); err != nil {
		t.Fatal(err)
	}

	fresh, _ := journalClone(t, remote, jpath, 0)
	before := fresh.Head()
	res, err := fresh.ReplayJournal(ctx, remote)
	if err != nil {
		t.Fatal(err)
	}
	if res.Replayed != 0 || res.Dropped != 1 || fresh.Head() != before {
		t.Fatalf("replay = %+v, head moved = %v; want the rebased move dropped", res, fresh.Head() != before)
	}
	if got := mustRead(t, fresh, "cards/a/1/A1.md"); !strings.Contains(got, "rank: c") || !strings.Contains(got, "progress: 50") {
		t.Fatalf("the stale move overwrote a later external edit:\n%s", got)
	}
}

func TestJournalIdentityRefusesAnAmbiguousLegacyMoveAfterUpgrade(t *testing.T) {
	ctx := context.Background()
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	old := cloneFull(t, remote)
	bareJournalReorder(t, old, "a")
	if err := old.Push(ctx, remote); err != nil {
		t.Fatal(err)
	}
	bareJournalReorder(t, old, "b")
	jpath := filepath.Join(t.TempDir(), "board.json")
	opts := old.opts
	opts.Journal = jpath
	upgraded := Open(old.Storer(), opts)
	if _, err := upgraded.ReplayJournal(ctx, remote); err != nil {
		t.Fatal(err)
	}
	j := readJournal(t, jpath)
	if len(j.Commits) != 1 || ParseTrailers(j.Commits[0].Message).ActionID != "" {
		t.Fatalf("legacy backlog = %+v", j.Commits)
	}
	original, err := os.ReadFile(jpath)
	if err != nil {
		t.Fatal(err)
	}
	fresh, _ := journalClone(t, remote, jpath, 0)
	head := fresh.Head()
	for range 2 {
		res, err := fresh.ReplayJournal(ctx, remote)
		if !errors.Is(err, ErrJournalAmbiguous) || res.Replayed != 0 || res.Dropped != 0 {
			t.Fatalf("ambiguous replay = %+v, %v; want an error without replaying or dropping", res, err)
		}
		if fresh.Head() != head || fresh.JournalTaken() {
			t.Fatal("ambiguous replay changed the branch or took the journal")
		}
		got, err := os.ReadFile(jpath)
		if err != nil || !bytes.Equal(got, original) {
			t.Fatalf("ambiguous replay rewrote the journal: %v", err)
		}
	}
	if _, err := fresh.Commit(Action{Name: "update"}, []FileWrite{{Path: "extra.md", Data: []byte("new")}}); !errors.Is(err, ErrJournalWrite) {
		t.Fatalf("commit after ambiguous replay = %v", err)
	}
}

func TestJournalIdentityRefusesALegacyRebaseBeforeChangingAnyEntry(t *testing.T) {
	ctx := context.Background()
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	old := cloneFull(t, remote)
	bareJournalReorder(t, old, "a")
	jpath := filepath.Join(t.TempDir(), "board.json")
	opts := old.opts
	opts.Journal = jpath
	upgraded := Open(old.Storer(), opts)
	if _, err := upgraded.ReplayJournal(ctx, remote); err != nil {
		t.Fatal(err)
	}
	other := cloneFull(t, remote)
	commitFile(t, other, "external progress", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 50\n---\n")
	if err := other.Push(ctx, remote); err != nil {
		t.Fatal(err)
	}
	tip, _, err := old.Fetch(ctx, remote)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Rebase(tip); err != nil {
		t.Fatal(err)
	}
	if err := old.Push(ctx, remote); err != nil {
		t.Fatal(err)
	}
	later := cloneFull(t, remote)
	commitFile(t, later, "external rank", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 50\nrank: c\n---\n")
	if err := later.Push(ctx, remote); err != nil {
		t.Fatal(err)
	}
	j := readJournal(t, jpath)
	j.Commits = append([]journalCommit{{Message: Action{Name: "create", ID: "new-action"}.message(), Author: journalSig{Email: "alice@example.test"}, Changes: []fileChange{{Path: "extra.md", Ours: []byte("new")}}}}, j.Commits...)
	data, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jpath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	fresh, _ := journalClone(t, remote, jpath, 0)
	head := fresh.Head()
	res, err := fresh.ReplayJournal(ctx, remote)
	if !errors.Is(err, ErrJournalAmbiguous) || fresh.Head() != head || res.Replayed != 0 || res.Dropped != 0 {
		t.Fatalf("legacy rebase replay = %+v, %v; changed head = %v", res, err, fresh.Head() != head)
	}
	if got := mustRead(t, fresh, "cards/a/1/A1.md"); !strings.Contains(got, "rank: c") {
		t.Fatalf("late external edit changed: %s", got)
	}
	got, err := os.ReadFile(jpath)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("journal changed: %v", err)
	}
}

// legacyBacklog leaves ID-less bare moves of one card in the same second
// unpushed on a clone without a journal, then has an upgraded run adopt
// them into a journal at jpath. Every entry has the same key.
func legacyBacklog(t *testing.T, remote Remote, jpath string, ranks ...string) []byte {
	t.Helper()
	old := cloneFull(t, remote)
	for _, rank := range ranks {
		bareJournalReorder(t, old, rank)
	}
	opts := old.opts
	opts.Journal = jpath
	if _, err := Open(old.Storer(), opts).ReplayJournal(context.Background(), remote); err != nil {
		t.Fatal(err)
	}
	j := readJournal(t, jpath)
	if len(j.Commits) != len(ranks) || j.Commits[0].key() != j.Commits[len(ranks)-1].key() {
		t.Fatalf("legacy backlog = %+v, want %d entries of one key", j.Commits, len(ranks))
	}
	data, err := os.ReadFile(jpath)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// A replay cut short after its commits, before the journal was rewritten,
// leaves on the clone a commit with an ID-less entry's key under a new hash.
// It is the replay's own, not a commit the remote has: the next replay on
// that clone counts it as given, and does not refuse forever.
func TestJournalIdentityResumesALegacyReplayCutShortAfterItsCommits(t *testing.T) {
	ctx := context.Background()
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	before := legacyBacklog(t, remote, jpath, "b")
	fresh, dir := journalClone(t, remote, jpath, 0)
	if res, err := fresh.ReplayJournal(ctx, remote); err != nil || res.Replayed != 1 {
		t.Fatalf("first replay = %+v, %v; want the entry replayed", res, err)
	}
	head := fresh.Head()
	// Cut short: the journal rewrite never happened.
	if err := os.WriteFile(jpath, before, 0o600); err != nil {
		t.Fatal(err)
	}

	again := Open(filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault()), Options{Committer: serverID, Dir: dir, Journal: jpath})
	res, err := again.ReplayJournal(ctx, remote)
	if err != nil || res.Replayed != 0 || res.Dropped != 1 {
		t.Fatalf("replay on the reopened clone = %+v, %v; want the entry counted as given", res, err)
	}
	if again.Head() != head || !again.JournalTaken() {
		t.Fatal("the resumed replay moved the branch or did not take the journal")
	}
}

// Two ID-less entries of one key, cut short after the first was replayed:
// the next replay gives exactly the second, counting rather than matching,
// so neither the first is applied twice nor the second lost.
func TestJournalIdentityResumesTwoLegacyEntriesOfOneKeyCutShortBetweenThem(t *testing.T) {
	ctx := context.Background()
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	full := legacyBacklog(t, remote, jpath, "a", "b")
	var j journalFile
	if err := json.Unmarshal(full, &j); err != nil {
		t.Fatal(err)
	}
	j.Commits = j.Commits[:1]
	first, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jpath, first, 0o600); err != nil {
		t.Fatal(err)
	}
	fresh, dir := journalClone(t, remote, jpath, 0)
	if res, err := fresh.ReplayJournal(ctx, remote); err != nil || res.Replayed != 1 {
		t.Fatalf("replay of the first entry = %+v, %v", res, err)
	}
	if err := os.WriteFile(jpath, full, 0o600); err != nil {
		t.Fatal(err)
	}

	again := Open(filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault()), Options{Committer: serverID, Dir: dir, Journal: jpath})
	res, err := again.ReplayJournal(ctx, remote)
	if err != nil || res.Replayed != 1 || res.Dropped != 1 {
		t.Fatalf("resumed replay = %+v, %v; want the first counted as given and the second replayed", res, err)
	}
	if got := mustRead(t, again, "cards/a/1/A1.md"); !strings.Contains(got, "rank: b") {
		t.Fatalf("the second entry was lost:\n%s", got)
	}
}

// Cut short after both entries of one key were replayed: both are counted
// as given. Replaying them again would write the first entry's value over
// the second and back — two commits for nothing.
func TestJournalIdentityDoesNotReplayAgainWhatACutShortReplayGave(t *testing.T) {
	ctx := context.Background()
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	full := legacyBacklog(t, remote, jpath, "a", "b")
	fresh, dir := journalClone(t, remote, jpath, 0)
	if res, err := fresh.ReplayJournal(ctx, remote); err != nil || res.Replayed != 2 {
		t.Fatalf("first replay = %+v, %v; want both entries replayed", res, err)
	}
	head := fresh.Head()
	if err := os.WriteFile(jpath, full, 0o600); err != nil {
		t.Fatal(err)
	}

	again := Open(filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault()), Options{Committer: serverID, Dir: dir, Journal: jpath})
	res, err := again.ReplayJournal(ctx, remote)
	if err != nil || res.Replayed != 0 || res.Dropped != 2 || again.Head() != head {
		t.Fatalf("resumed replay = %+v, %v, head moved = %v; want both counted as given", res, err, again.Head() != head)
	}
}

// An entry dropped by its own hash is not also a replay of another entry of
// its key: on a reopened clone whose branch holds the first entry, a second
// one of the same key that never reached the branch — written to the journal
// before a crash moved the branch — is still replayed.
func TestJournalIdentityDoesNotCountAnEntrysOwnCommitAsAnothersReplay(t *testing.T) {
	ctx := context.Background()
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	dir := t.TempDir()
	clone, err := Clone(ctx, filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault()), remote, Options{Committer: serverID, Dir: dir}, 0)
	if err != nil {
		t.Fatal(err)
	}
	bareJournalReorder(t, clone, "a")
	opts := clone.opts
	opts.Journal = jpath
	if _, err := Open(clone.Storer(), opts).ReplayJournal(ctx, remote); err != nil {
		t.Fatal(err)
	}
	j := readJournal(t, jpath)
	if len(j.Commits) != 1 {
		t.Fatalf("journal = %+v, want the one move", j.Commits)
	}
	second := j.Commits[0]
	second.Hash = "0000000000000000000000000000000000000001"
	second.Changes = []fileChange{{Path: "cards/c/3/C3.md", Ours: []byte("---\ntitle: c\n---\n")}}
	j.Commits = append(j.Commits, second)
	data, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jpath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	again := Open(filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault()), Options{Committer: serverID, Dir: dir, Journal: jpath})
	res, err := again.ReplayJournal(ctx, remote)
	if err != nil || res.Dropped != 1 || res.Replayed != 1 {
		t.Fatalf("replay = %+v, %v; want the first dropped by its hash and the second replayed", res, err)
	}
	if got := mustRead(t, again, "cards/c/3/C3.md"); !strings.Contains(got, "title: c") {
		t.Fatalf("the second entry was not replayed:\n%s", got)
	}
}
