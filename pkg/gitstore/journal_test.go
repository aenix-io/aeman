package gitstore

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-billy/v5/osfs"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage/filesystem"
	"github.com/go-git/go-git/v5/storage/memory"
)

// The clone lives in a directory the system may clean at any time; the
// journal is where a commit the remote has not seen yet lives as well. It
// is a snapshot of the unpushed commits, not a log: it holds exactly what a
// replay needs and is emptied once everything is pushed, so it cannot grow
// past what the remote has not taken. It is written whole through a
// temporary file and a rename, so a crash leaves the old snapshot or the
// new one, never half of one.

// journalClone clones the remote into a fresh directory with a journal at
// jpath.
func journalClone(t *testing.T, remote Remote, jpath string, max int64) (*Repo, string) {
	t.Helper()
	dir := t.TempDir()
	s := filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault())
	r, err := Clone(context.Background(), s, remote, Options{Committer: serverID, Dir: dir, Journal: jpath, JournalMax: max}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return r, dir
}

func readJournal(t *testing.T, path string) journalFile {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}
	var j journalFile
	if err := json.Unmarshal(data, &j); err != nil {
		t.Fatalf("decode journal: %v", err)
	}
	return j
}

func TestJournalHoldsEveryUnpushedCommitOldestFirst(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, _ := journalClone(t, remote, jpath, 0)

	commitFile(t, r, "first", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 30\n---\n")
	commitFile(t, r, "second", "cards/c/3/C3.md", "---\ntitle: c\n---\n")

	j := readJournal(t, jpath)
	if len(j.Commits) != 2 {
		t.Fatalf("journal holds %d commits, want the 2 unpushed", len(j.Commits))
	}
	if !strings.Contains(j.Commits[0].Message, "first") || !strings.Contains(j.Commits[1].Message, "second") {
		t.Fatalf("journal order: %q then %q, want oldest first", j.Commits[0].Message, j.Commits[1].Message)
	}
	if got := j.Commits[1].Changes; len(got) != 1 || got[0].Path != "cards/c/3/C3.md" || got[0].Base != nil {
		t.Fatalf("second commit's changes = %+v, want one create of cards/c/3/C3.md", got)
	}
}

// Once everything is pushed the journal holds no commit but keeps the head
// it was written at: that is what tells a damaged clone the journal covers
// from one a run without a journal committed to since.
func TestJournalIsEmptiedOnceEverythingIsPushed(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, _ := journalClone(t, remote, jpath, 0)
	commitFile(t, r, "update", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 30\n---\n")

	if err := r.Push(context.Background(), remote); err != nil {
		t.Fatal(err)
	}
	j := readJournal(t, jpath)
	if len(j.Commits) != 0 || j.Head != r.Head().String() {
		t.Fatalf("journal after the push: %d commits at %s, want none at the head %s", len(j.Commits), j.Head, r.Head())
	}
}

// A journal covers a clone only at the head it was written at. A run that
// keeps no journal — an older version, rolled back to — moves the branch
// without it, and the clone then holds commits the journal lacks.
func TestJournalCoversACloneOnlyAtTheHeadItWasWrittenAt(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, dir := journalClone(t, remote, jpath, 0)
	commitFile(t, r, "update", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 30\n---\n")
	s := filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault())
	opts := Options{Committer: serverID, Dir: dir, Journal: jpath}
	if !JournalCovers(s, opts) {
		t.Fatal("the journal does not cover the clone it was just written from")
	}

	older := Open(s, Options{Committer: serverID, Dir: dir})
	commitFile(t, older, "unjournalled", "cards/c/3/C3.md", "---\ntitle: c\n---\n")
	if JournalCovers(s, opts) {
		t.Fatal("the journal covers a clone committed to without it")
	}
	if JournalCovers(s, Options{Committer: serverID, Dir: dir}) {
		t.Fatal("no journal covers a clone")
	}
}

// A run without a journal rebases an entry under a new hash and pushes it,
// and a later write changes the same field. The entry is the same commit —
// author, date and message survive a rebase — and is not replayed over it.
func TestReplayDropsAnEntryARunWithoutTheJournalRebasedAndPushed(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, dir := journalClone(t, remote, jpath, 0)
	commitFile(t, r, "ours", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 55\n---\n")
	other := cloneFull(t, remote)
	commitFile(t, other, "other", "cards/c/3/C3.md", "---\ntitle: c\n---\n")
	if err := other.Push(context.Background(), remote); err != nil {
		t.Fatal(err)
	}

	older := Open(filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault()), Options{Committer: serverID, Dir: dir})
	tip, _, err := older.Fetch(context.Background(), remote)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := older.Rebase(tip); err != nil || res.Replayed != 1 {
		t.Fatalf("rebase = %+v, %v; want ours replayed under a new hash", res, err)
	}
	if err := older.Push(context.Background(), remote); err != nil {
		t.Fatal(err)
	}
	later := cloneFull(t, remote)
	commitFile(t, later, "later", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 60\n---\n")
	if err := later.Push(context.Background(), remote); err != nil {
		t.Fatal(err)
	}

	fresh, _ := journalClone(t, remote, jpath, 0)
	res, err := fresh.ReplayJournal(context.Background(), remote)
	if err != nil {
		t.Fatal(err)
	}
	if res.Replayed != 0 || res.Dropped != 1 {
		t.Fatalf("replay = %+v, want the rebased entry dropped", res)
	}
	if got := mustRead(t, fresh, "cards/a/1/A1.md"); !strings.Contains(got, "progress: 60") {
		t.Fatalf("a rebased journal entry overwrote a later write:\n%s", got)
	}
}

// A push that finishes after the store was adopted pushed from the store
// that was replaced: it must not move the adopted store's tracking ref to a
// commit that store may not hold.
func TestAPushThatFinishesAfterAnAdoptLeavesTheAdoptedStoreAlone(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, dir := journalClone(t, remote, jpath, 0)
	head := commitFile(t, r, "update", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 80\n---\n")
	gen := r.gen.Load()
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	fresh, err := Clone(context.Background(), filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault()), remote, Options{Committer: serverID, Dir: dir, Journal: jpath}, 0)
	if err != nil {
		t.Fatal(err)
	}
	tip := fresh.RemoteTip()
	if err := r.Adopt(fresh); err != nil {
		t.Fatal(err)
	}

	if err := r.markPushed(head, gen); err != nil {
		t.Fatal(err)
	}
	if got := r.RemoteTip(); got != tip {
		t.Fatalf("tracking ref after a push from the replaced store = %s, want the adopted store's %s", got, tip)
	}
}

// The case the journal exists for: the clone's directory is removed with a
// commit the remote has not seen. A fresh clone replays it, and the push
// that follows brings it to the remote.
func TestJournalReplaysAWriteWhoseCloneWasRemoved(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, dir := journalClone(t, remote, jpath, 0)
	commitFile(t, r, "update", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 80\n---\n")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}

	fresh, _ := journalClone(t, remote, jpath, 0)
	res, err := fresh.ReplayJournal(context.Background(), remote)
	if err != nil {
		t.Fatal(err)
	}
	if res.Replayed != 1 {
		t.Fatalf("replay = %+v, want the lost commit replayed", res)
	}
	if got := mustRead(t, fresh, "cards/a/1/A1.md"); !strings.Contains(got, "progress: 80") {
		t.Fatalf("the replayed write is not on the branch:\n%s", got)
	}
	if err := fresh.Push(context.Background(), remote); err != nil {
		t.Fatal(err)
	}
	check := cloneFull(t, remote)
	if got := mustRead(t, check, "cards/a/1/A1.md"); !strings.Contains(got, "progress: 80") {
		t.Fatalf("the replayed write did not reach the remote:\n%s", got)
	}
}

// A crash between a push and the journal update leaves a journal of commits
// the remote already has. Replaying it changes nothing and empties it.
func TestJournalReplayOfAlreadyPushedCommitsIsANoOp(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, _ := journalClone(t, remote, jpath, 0)
	commitFile(t, r, "update", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 80\n---\n")
	stale, err := os.ReadFile(jpath)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Push(context.Background(), remote); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jpath, stale, 0o600); err != nil {
		t.Fatal(err)
	}

	fresh, _ := journalClone(t, remote, jpath, 0)
	before := fresh.Head()
	res, err := fresh.ReplayJournal(context.Background(), remote)
	if err != nil {
		t.Fatal(err)
	}
	if res.Replayed != 0 || res.Dropped != 1 || fresh.Head() != before {
		t.Fatalf("replay = %+v, head moved = %v; want the pushed commit dropped and no new commit", res, fresh.Head() != before)
	}
	if j := readJournal(t, jpath); len(j.Commits) != 0 {
		t.Fatalf("journal after a no-op replay holds %d commits, want none", len(j.Commits))
	}
}

// A rebase passes through a branch reset onto the remote tip with nothing
// of ours on it yet. The journal is never written in that state: after the
// rebase it lists the replayed commits, which are still unpushed.
func TestJournalKeepsTheCommitsARebaseReplays(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	a, _ := journalClone(t, remote, jpath, 0)
	b := cloneFull(t, remote)
	commitFile(t, a, "ours", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 80\n---\n")
	commitFile(t, b, "theirs", "cards/b/2/B2.md", "---\ntitle: b\nzone: red\n---\n")
	tip := pushRejected(t, remote, a, b)

	if _, err := a.Rebase(tip); err != nil {
		t.Fatal(err)
	}
	j := readJournal(t, jpath)
	if len(j.Commits) != 1 || !strings.Contains(j.Commits[0].Message, "ours") {
		t.Fatalf("journal after the rebase = %+v, want our one replayed commit", j.Commits)
	}
}

// The journal only grows while the remote is unreachable. Past its cap a
// new write is refused before anything is committed — what was accepted
// stays, nothing is dropped to make room.
func TestJournalPastItsCapRefusesNewWritesAndKeepsAccepted(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, _ := journalClone(t, remote, jpath, 1)
	commitFile(t, r, "accepted", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 30\n---\n")
	head := r.Head()

	_, err := r.Commit(Action{Name: "refused", Actor: "kvaps", Summary: "refused"}, []FileWrite{
		{Path: "cards/c/3/C3.md", Data: []byte("---\ntitle: c\n---\n")},
	})
	if !errors.Is(err, ErrJournalFull) {
		t.Fatalf("commit past the cap: %v, want ErrJournalFull", err)
	}
	if r.Head() != head {
		t.Fatal("the refused write was committed")
	}
	if j := readJournal(t, jpath); len(j.Commits) != 1 {
		t.Fatalf("journal holds %d commits, want the accepted one kept", len(j.Commits))
	}
	if err := r.Push(context.Background(), remote); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Commit(Action{Name: "after", Actor: "kvaps", Summary: "after"}, []FileWrite{
		{Path: "cards/c/3/C3.md", Data: []byte("---\ntitle: c\n---\n")},
	}); err != nil {
		t.Fatalf("commit once the push emptied the journal: %v", err)
	}
}

// A process killed while writing the journal leaves its temporary file.
// The next write removes every such leftover, so they cannot pile up.
func TestJournalRemovesTemporaryFilesACrashLeft(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jdir := t.TempDir()
	jpath := filepath.Join(jdir, "board.json")
	leftover := jpath + ".tmp-12345"
	if err := os.WriteFile(leftover, []byte("{\"half"), 0o600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(jdir, "other.json.tmp-1")
	if err := os.WriteFile(other, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r, _ := journalClone(t, remote, jpath, 0)

	commitFile(t, r, "update", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 30\n---\n")
	if _, err := os.Stat(leftover); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("leftover temporary file: %v, want it removed", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("another journal's temporary file was touched: %v", err)
	}
}

// A journal that does not decode (or belongs to another branch) is not
// replayed and does not stop the repository: it is moved aside under a
// name the error gives, and the next write starts a fresh one.
func TestJournalThatDoesNotDecodeIsSetAside(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	if err := os.WriteFile(jpath, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, _ := journalClone(t, remote, jpath, 0)
	before := r.Head()

	_, err := r.ReplayJournal(context.Background(), remote)
	var bad *JournalCorruptError
	if !errors.As(err, &bad) || !errors.Is(err, ErrJournalCorrupt) {
		t.Fatalf("replay of a broken journal: %v, want a JournalCorruptError", err)
	}
	if data, rerr := os.ReadFile(bad.Aside); rerr != nil || string(data) != "not json" {
		t.Fatalf("set-aside copy %s: %q, %v", bad.Aside, data, rerr)
	}
	if r.Head() != before {
		t.Fatal("a broken journal changed the branch")
	}
	commitFile(t, r, "update", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 30\n---\n")
	if j := readJournal(t, jpath); len(j.Commits) != 1 {
		t.Fatalf("fresh journal holds %d commits, want 1", len(j.Commits))
	}
}

// No journal configured — the in-memory stores, the migration — writes
// nothing and replays nothing.
func TestNoJournalWritesNothing(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	r, dir := journalClone(t, remote, "", 0)
	commitFile(t, r, "update", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 30\n---\n")
	if res, err := r.ReplayJournal(context.Background(), remote); err != nil || res != (RebaseResult{}) {
		t.Fatalf("replay without a journal: %+v, %v", res, err)
	}
	entries, err := os.ReadDir(filepath.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".json") {
			t.Fatalf("a journal was written without one configured: %s", e.Name())
		}
	}
}

// A store removed under the process lists no unpushed commits — its refs
// are gone — and that must not read as "everything pushed": the journal is
// then the only copy, and it stays exactly as it was.
func TestJournalIsKeptWhenTheStoreIsGoneUnderASync(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, dir := journalClone(t, remote, jpath, 0)
	commitFile(t, r, "update", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 80\n---\n")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}

	_ = r.syncJournal()
	_, _, _ = r.Fetch(context.Background(), remote)
	_ = r.ResetTo(r.RemoteTip())
	if j := readJournal(t, jpath); len(j.Commits) != 1 {
		t.Fatalf("journal after syncs on a removed store holds %d commits, want the 1 it had", len(j.Commits))
	}
}

// The journal is written before the branch moves: a process that stops
// between the two leaves a journal that has the commit, never a clone that
// has a commit the journal lacks. A journal that cannot be written refuses
// the commit, so no write lives only in the cache.
func TestACommitWhoseJournalCannotBeWrittenIsRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not stop a write on Windows")
	}
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jdir := t.TempDir()
	r, _ := journalClone(t, remote, filepath.Join(jdir, "board.json"), 0)
	head := r.Head()
	if err := os.Chmod(jdir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(jdir, 0o700) })

	_, err := r.Commit(Action{Name: "update", Actor: "kvaps", Summary: "x"}, []FileWrite{
		{Path: "cards/a/1/A1.md", Data: []byte("---\ntitle: a\nprogress: 80\n---\n")},
	})
	if !errors.Is(err, ErrJournalWrite) {
		t.Fatalf("commit with an unwritable journal: %v, want ErrJournalWrite", err)
	}
	if r.Head() != head {
		t.Fatal("the branch moved to a commit the journal does not hold")
	}
	if r.JournalErr() == nil {
		t.Fatal("JournalErr does not report the failed write")
	}
}

// A journal of another branch, or of a format this build does not read, is
// not replayed onto this one: it is set aside like one that does not decode.
func TestJournalOfAnotherBranchOrVersionIsSetAside(t *testing.T) {
	for name, body := range map[string]string{
		"branch":  `{"version":1,"branch":"refs/heads/other","commits":[]}`,
		"version": `{"version":99,"branch":"refs/heads/main","commits":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			remote, _ := newTestRemote(t)
			seedRemote(t, remote)
			jpath := filepath.Join(t.TempDir(), "board.json")
			if err := os.WriteFile(jpath, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			r, _ := journalClone(t, remote, jpath, 0)
			_, err := r.ReplayJournal(context.Background(), remote)
			var bad *JournalCorruptError
			if !errors.As(err, &bad) {
				t.Fatalf("replay = %v, want a JournalCorruptError", err)
			}
			if _, err := os.Stat(bad.Aside); err != nil {
				t.Fatalf("set-aside copy: %v", err)
			}
		})
	}
}

// A fetch that brings another replica's push moves the remote tip to a
// commit the local branch does not have. That does not make the local
// history unpushed: the count stops at what the remote has, and the fetch
// leaves the journal alone — a replay of the board's whole history would
// bring back what the other replica deleted.
func TestAFetchOfAMovedRemoteJournalsNothing(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	a, _ := journalClone(t, remote, jpath, 0)
	b := cloneFull(t, remote)
	if _, err := b.Commit(Action{Name: "delete", Actor: "kvaps", Summary: "x"}, []FileWrite{{Path: "cards/b/2/B2.md"}}); err != nil {
		t.Fatal(err)
	}
	if err := b.Push(context.Background(), remote); err != nil {
		t.Fatal(err)
	}

	if _, moved, err := a.Fetch(context.Background(), remote); err != nil || !moved {
		t.Fatalf("fetch: moved=%v err=%v", moved, err)
	}
	if n, err := a.Unpushed(); err != nil || n != 0 {
		t.Fatalf("unpushed after the fetch = %d, %v; want 0", n, err)
	}
	if _, err := os.Stat(jpath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("journal after the fetch: %v, want none", err)
	}
}

// Local commits on top of a remote that moved are counted, and only they.
func TestUnpushedCountsOnlyTheLocalCommitsOnceTheRemoteMoved(t *testing.T) {
	remote, a, b := twoReplicas(t)
	commitFile(t, a, "ours", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 80\n---\n")
	commitFile(t, b, "theirs", "cards/b/2/B2.md", "---\ntitle: b\nzone: red\n---\n")
	_ = pushRejected(t, remote, a, b)
	if n, err := a.Unpushed(); err != nil || n != 1 {
		t.Fatalf("unpushed = %d, %v; want our 1", n, err)
	}
}

// A journal entry the store already holds — pushed before a crash kept the
// journal from saying so, or still on a reopened clone — is not replayed:
// replaying it would write its old values over what came after.
func TestReplaySkipsWhatTheStoreAlreadyHas(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, _ := journalClone(t, remote, jpath, 0)
	commitFile(t, r, "ours", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 55\n---\n")
	stale, err := os.ReadFile(jpath)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Push(context.Background(), remote); err != nil {
		t.Fatal(err)
	}
	later := cloneFull(t, remote)
	commitFile(t, later, "later", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 60\n---\n")
	if err := later.Push(context.Background(), remote); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jpath, stale, 0o600); err != nil {
		t.Fatal(err)
	}

	fresh, _ := journalClone(t, remote, jpath, 0)
	res, err := fresh.ReplayJournal(context.Background(), remote)
	if err != nil {
		t.Fatal(err)
	}
	if res.Replayed != 0 || res.Dropped != 1 {
		t.Fatalf("replay = %+v, want the pushed commit dropped", res)
	}
	if got := mustRead(t, fresh, "cards/a/1/A1.md"); !strings.Contains(got, "progress: 60") {
		t.Fatalf("a stale journal entry overwrote a later write:\n%s", got)
	}
}

// A process that stops after the journal is written and the commit object
// is stored, but before the branch moves, leaves a commit whose object is in
// the store and on no branch. That is not a commit the store holds: replay
// gives it.
func TestReplayGivesACommitWhoseObjectIsStoredButNotOnTheBranch(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, _ := journalClone(t, remote, jpath, 0)
	before := r.Head()
	commitFile(t, r, "update", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 80\n---\n")
	journalled, err := os.ReadFile(jpath)
	if err != nil {
		t.Fatal(err)
	}
	// The branch as it was before the move; the object stays in the store.
	if err := r.ResetTo(before); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jpath, journalled, 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := r.ReplayJournal(context.Background(), remote)
	if err != nil || res.Replayed != 1 {
		t.Fatalf("replay = %+v, %v; want the unlanded commit given", res, err)
	}
	if got := mustRead(t, r, "cards/a/1/A1.md"); !strings.Contains(got, "progress: 80") {
		t.Fatalf("the unlanded commit is not on the branch:\n%s", got)
	}
}

// A store opened over a journal it has not replayed yet — a fresh clone,
// a reopened one, one adopted — holds less than the journal. Until the
// replay runs, nothing it does rewrites the journal from it, and a commit
// on it is refused: either would drop what only the journal has.
func TestAJournalIsLeftAloneUntilItIsReplayed(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, dir := journalClone(t, remote, jpath, 0)
	commitFile(t, r, "update", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 80\n---\n")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}

	fresh, _ := journalClone(t, remote, jpath, 0)
	_ = fresh.ResetTo(fresh.RemoteTip())
	if _, err := fresh.Rebase(fresh.RemoteTip()); err != nil {
		t.Fatal(err)
	}
	_ = fresh.syncJournal()
	if _, err := fresh.Commit(Action{Name: "other", Actor: "kvaps", Summary: "x"}, []FileWrite{
		{Path: "cards/c/3/C3.md", Data: []byte("---\ntitle: c\n---\n")},
	}); !errors.Is(err, ErrJournalWrite) {
		t.Fatalf("commit before the replay: %v, want ErrJournalWrite", err)
	}
	if j := readJournal(t, jpath); len(j.Commits) != 1 {
		t.Fatalf("journal before the replay holds %d commits, want the 1 it had", len(j.Commits))
	}

	if res, err := fresh.ReplayJournal(context.Background(), remote); err != nil || res.Replayed != 1 {
		t.Fatalf("replay = %+v, %v", res, err)
	}
	commitFile(t, fresh, "after", "cards/c/3/C3.md", "---\ntitle: c\n---\n")
}

// Recovery in place: a Repo whose directory was removed adopts a clone made
// again into the same directory, replays its journal, and every holder of
// the original Repo reads and pushes through it as before.
func TestAdoptTakesOverACloneMadeAgainInTheSameDirectory(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, dir := journalClone(t, remote, jpath, 0)
	commitFile(t, r, "update", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 80\n---\n")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := r.CheckStore(); !errors.Is(err, ErrStoreLost) {
		t.Fatalf("check before recovery: %v, want ErrStoreLost", err)
	}

	s := filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault())
	fresh, err := Clone(context.Background(), s, remote, Options{Committer: serverID, Dir: dir, Journal: jpath}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Adopt(fresh); err != nil {
		t.Fatal(err)
	}
	if err := r.CheckStore(); err != nil {
		t.Fatalf("check after recovery: %v", err)
	}
	if res, err := r.ReplayJournal(context.Background(), remote); err != nil || res.Replayed != 1 {
		t.Fatalf("replay = %+v, %v; want the lost commit replayed", res, err)
	}
	if got := mustRead(t, r, "cards/a/1/A1.md"); !strings.Contains(got, "progress: 80") {
		t.Fatalf("the replayed write is not on the adopted store:\n%s", got)
	}
	if err := r.Push(context.Background(), remote); err != nil {
		t.Fatal(err)
	}
	if got := mustRead(t, cloneFull(t, remote), "cards/a/1/A1.md"); !strings.Contains(got, "progress: 80") {
		t.Fatalf("the replayed write did not reach the remote:\n%s", got)
	}
}

// Adopt is for the same store made again, nothing else: a clone of another
// directory is refused and the Repo keeps its own store.
func TestAdoptRefusesAnotherDirectory(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	r, _ := journalClone(t, remote, "", 0)
	other, _ := journalClone(t, remote, "", 0)
	if err := r.Adopt(other); err == nil {
		t.Fatal("adopted a clone of another directory")
	}
}

// A journal removed while its clone survived is rewritten from the branch.
func TestSyncJournalRewritesAShortJournalFromTheBranch(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, _ := journalClone(t, remote, jpath, 0)
	commitFile(t, r, "update", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 30\n---\n")
	if err := os.Remove(jpath); err != nil {
		t.Fatal(err)
	}
	if err := r.syncJournal(); err != nil {
		t.Fatal(err)
	}
	if j := readJournal(t, jpath); len(j.Commits) != 1 {
		t.Fatalf("journal after syncJournal holds %d commits, want 1", len(j.Commits))
	}
}

// A clone with unpushed commits and no journal — an older run's, or one kept
// before a journal was configured — starts its journal from them when it
// takes the journal in, whatever else happens to it next.
func TestReplayWithoutAJournalStartsOneFromTheClone(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	r, _ := journalClone(t, remote, "", 0)
	commitFile(t, r, "update", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 80\n---\n")
	jpath := filepath.Join(t.TempDir(), "board.json")
	reopened := Open(r.Storer(), Options{Committer: serverID, Dir: r.Dir(), Journal: jpath})

	if _, err := reopened.ReplayJournal(context.Background(), remote); err != nil {
		t.Fatal(err)
	}
	if j := readJournal(t, jpath); len(j.Commits) != 1 {
		t.Fatalf("journal after taking it in holds %d commits, want the clone's 1", len(j.Commits))
	}
}

// A served clone is shallow (depth 1). A journal entry the remote already
// has, with another replica's commit pushed on top of it since, lies past
// the clone's boundary, where the loaded history cannot see it. The replay
// deepens to the journal's oldest commit first rather than taking it for an
// unpushed one and writing its old values over the newer ones.
func TestReplayOnAShallowCloneDoesNotUndoALaterPush(t *testing.T) {
	remote, _ := bareRemote(t, 3)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, _ := journalClone(t, remote, jpath, 0)
	commitFile(t, r, "ours", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 55\n---\n")
	stale, err := os.ReadFile(jpath)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Push(context.Background(), remote); err != nil {
		t.Fatal(err)
	}
	later := cloneFull(t, remote)
	commitFile(t, later, "later", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 60\n---\n")
	if err := later.Push(context.Background(), remote); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jpath, stale, 0o600); err != nil {
		t.Fatal(err)
	}

	fresh, err := Clone(context.Background(), memory.NewStorage(), remote, Options{Committer: serverID, Journal: jpath}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if shallow, _ := fresh.st().Shallow(); len(shallow) == 0 {
		t.Fatal("the clone is not shallow: the test does not test the boundary")
	}
	res, err := fresh.ReplayJournal(context.Background(), remote)
	if err != nil {
		t.Fatal(err)
	}
	if res.Replayed != 0 || res.Dropped != 1 {
		t.Fatalf("replay = %+v, want the pushed commit dropped", res)
	}
	if got := mustRead(t, fresh, "cards/a/1/A1.md"); !strings.Contains(got, "progress: 60") {
		t.Fatalf("a pushed journal entry undid a later push:\n%s", got)
	}
}

// A group run again after its store was lost may have taken its share in a
// repository before the loss — kept, or brought back by the journal. Its
// commit carries the group's id (Aeman-Group), and a rerun (RerunSince
// set) leaves a repository holding that id alone: a second commit would
// repeat a delta like an appended note. Another group of the same action —
// one action can drain in more than one group, within the same second — is
// not taken for it.
func TestARerunSkipsARepositoryThatAlreadyHasTheGroup(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	r, _ := journalClone(t, remote, "", 0)
	be := NewBackend(r, BackendOptions{})
	started := time.Now()
	write := func(a Action, progress int) plumbing.Hash {
		t.Helper()
		ctx, flush := WithScope(ctxAs("kvaps"), a)
		bd, err := be.LoadBoard(ctx, "x")
		if err != nil {
			t.Fatal(err)
		}
		card, _ := findByID(bd, "A1")
		if err := be.SetProgress(ctx, bd, card, progress); err != nil {
			t.Fatal(err)
		}
		h, err := flush()
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	first := write(Action{Name: "progress", ID: "act-1", Group: "group-1"}, 70)
	if first.IsZero() {
		t.Fatal("the first run made no commit")
	}
	if got := ParseTrailers(mustCommit(t, r, first).Message).Group; got != "group-1" {
		t.Fatalf("the commit carries group %q, want group-1", got)
	}

	if h := write(Action{Name: "progress", ID: "act-1", Group: "group-1", RerunSince: started}, 75); !h.IsZero() || r.Head() != first {
		t.Fatalf("the rerun committed again in a repository that has its group: %s", h)
	}
	if h := write(Action{Name: "progress", ID: "act-1", Group: "group-2", RerunSince: started}, 75); h.IsZero() {
		t.Fatal("a rerun of another group of the same action was taken for the first one")
	}
}

// A rerun finds its group under a commit of another writer whose clock runs
// behind — or that kept an old committer date — and does not take it a
// second time: the walk is bounded generously, not at the first older commit.
func TestARerunFindsItsGroupUnderACommitWithALaggingClock(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	r, _ := journalClone(t, remote, "", 0)
	be := NewBackend(r, BackendOptions{})
	started := time.Now()
	ctx, flush := WithScope(ctxAs("kvaps"), Action{Name: "progress", ID: "act-1", Group: "group-1"})
	bd, err := be.LoadBoard(ctx, "x")
	if err != nil {
		t.Fatal(err)
	}
	card, _ := findByID(bd, "A1")
	if err := be.SetProgress(ctx, bd, card, 70); err != nil {
		t.Fatal(err)
	}
	if _, err := flush(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Commit(Action{Name: "other", Actor: "bob", Summary: "x", At: started.Add(-30 * time.Minute)},
		[]FileWrite{{Path: "cards/c/3/C3.md", Data: []byte("---\ntitle: c\n---\n")}}); err != nil {
		t.Fatal(err)
	}
	head := r.Head()

	ctx, flush = WithScope(ctxAs("kvaps"), Action{Name: "progress", ID: "act-1", Group: "group-1", RerunSince: started})
	bd, _ = be.LoadBoard(ctx, "x")
	card, _ = findByID(bd, "A1")
	if err := be.SetProgress(ctx, bd, card, 75); err != nil {
		t.Fatal(err)
	}
	if h, err := flush(); err != nil || !h.IsZero() || r.Head() != head {
		t.Fatalf("the rerun committed again under a lagging-clock commit: %s, %v", h, err)
	}
}

func mustCommit(t *testing.T, r *Repo, h plumbing.Hash) *object.Commit {
	t.Helper()
	c, err := r.CommitObject(h)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A replay that must deepen a shallow clone and cannot reach the remote is
// left pending: no error that stops a start, the journal untouched, and
// commits refused until a replay with the remote back gives it.
func TestAReplayThatCannotReachTheRemoteIsLeftPending(t *testing.T) {
	remote, _ := bareRemote(t, 3)
	jpath := filepath.Join(t.TempDir(), "board.json")
	dir := t.TempDir()
	s := filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault())
	r, err := Clone(context.Background(), s, remote, Options{Committer: serverID, Dir: dir, Journal: jpath}, 1)
	if err != nil {
		t.Fatal(err)
	}
	before := r.Head()
	commitFile(t, r, "update", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 80\n---\n")
	journalled, err := os.ReadFile(jpath)
	if err != nil {
		t.Fatal(err)
	}
	// A stop between the journal write and the branch move.
	if err := r.ResetTo(before); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jpath, journalled, 0o600); err != nil {
		t.Fatal(err)
	}
	reopened := Open(filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault()), Options{Committer: serverID, Dir: dir, Journal: jpath})
	away := Remote{URL: remote.URL + ".away"}
	if err := os.Rename(remote.URL, away.URL); err != nil {
		t.Fatal(err)
	}

	_, err = reopened.ReplayJournal(context.Background(), remote)
	if !errors.Is(err, ErrJournalPending) {
		t.Fatalf("offline replay: %v, want ErrJournalPending", err)
	}
	if _, err := reopened.Commit(Action{Name: "x", Actor: "kvaps", Summary: "x"}, []FileWrite{
		{Path: "cards/c/3/C3.md", Data: []byte("---\ntitle: c\n---\n")},
	}); !errors.Is(err, ErrJournalWrite) {
		t.Fatalf("commit with the replay pending: %v, want ErrJournalWrite", err)
	}
	if got, _ := os.ReadFile(jpath); string(got) != string(journalled) {
		t.Fatal("the pending journal was rewritten")
	}

	if err := os.Rename(away.URL, remote.URL); err != nil {
		t.Fatal(err)
	}
	res, err := reopened.ReplayJournal(context.Background(), remote)
	if err != nil || res.Replayed != 1 {
		t.Fatalf("replay with the remote back = %+v, %v", res, err)
	}
}

// A journal that does not decode and cannot be moved aside — its directory
// read-only — is not reported as set aside: it is still there, and the
// error says so instead of claiming the store took a fresh one.
func TestAnUnreadableJournalThatCannotBeMovedIsNotCalledSetAside(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not stop a rename on Windows")
	}
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jdir := t.TempDir()
	jpath := filepath.Join(jdir, "board.json")
	if err := os.WriteFile(jpath, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, _ := journalClone(t, remote, jpath, 0)
	if err := os.Chmod(jdir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(jdir, 0o700) })

	_, err := r.ReplayJournal(context.Background(), remote)
	if err == nil || errors.Is(err, ErrJournalCorrupt) {
		t.Fatalf("replay = %v, want an error that is not ErrJournalCorrupt", err)
	}
	if r.JournalTaken() {
		t.Fatal("a journal still in place was taken as replaced")
	}
}

// Deepening for the journal goes back as far as a rerun looks
// (RerunWindow), not a minute: a deepen by date stops at the first commit
// older than it and leaves out that commit's parents too, so another
// replica's commit with a clock behind ours, pushed on top of a journal
// entry that was already pushed, would hide the entry and the replay would
// write its old values over the newer ones.
func TestReplayDeepensPastACommitWithALaggingClock(t *testing.T) {
	remote, _ := bareRemote(t, 3)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, _ := journalClone(t, remote, jpath, 0)
	commitFile(t, r, "ours", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 55\n---\n")
	stale, err := os.ReadFile(jpath)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Push(context.Background(), remote); err != nil {
		t.Fatal(err)
	}
	later := cloneFull(t, remote)
	if _, err := later.Commit(Action{Name: "later", Actor: "bob", Summary: "x", At: at("2026-08-02T08:30:00Z")},
		[]FileWrite{{Path: "cards/a/1/A1.md", Data: []byte("---\ntitle: a\nprogress: 60\n---\n")}}); err != nil {
		t.Fatal(err)
	}
	if err := later.Push(context.Background(), remote); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jpath, stale, 0o600); err != nil {
		t.Fatal(err)
	}

	fresh, err := Clone(context.Background(), memory.NewStorage(), remote, Options{Committer: serverID, Journal: jpath}, 1)
	if err != nil {
		t.Fatal(err)
	}
	res, err := fresh.ReplayJournal(context.Background(), remote)
	if err != nil {
		t.Fatal(err)
	}
	if res.Dropped != 1 || res.Replayed != 0 {
		t.Fatalf("replay = %+v, want the pushed entry dropped", res)
	}
	if got := mustRead(t, fresh, "cards/a/1/A1.md"); !strings.Contains(got, "progress: 60") {
		t.Fatalf("a pushed entry hidden by a lagging clock undid a later write:\n%s", got)
	}
}

// A push that started on the old store finishes after restore() has cloned
// afresh into the same directory but before Adopt: the generation has not
// moved yet, so markPushed writes the old store's head as the tracking ref
// through the old storer, which reads and writes refs at the same path. The
// adopted clone then names a remote tip it does not hold, and the journal
// replay that restore runs next fails, on every retry, and at the next
// start, since openDomain replays before it fetches.
func TestAPushThatFinishesBetweenTheCloneAndTheAdoptLeavesTheFreshCloneAlone(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, dir := journalClone(t, remote, jpath, 0)
	head := commitFile(t, r, "update", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 80\n---\n")
	gen := r.gen.Load() // the push of head starts
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	// restore(): cloneOrOpen into the same directory...
	fresh, err := Clone(context.Background(), filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault()), remote, Options{Committer: serverID, Dir: dir, Journal: jpath}, 0)
	if err != nil {
		t.Fatal(err)
	}
	// ...the push finishes now...
	if err := r.markPushed(head, gen); err != nil {
		t.Fatal(err)
	}
	// ...then Adopt and the journal replay.
	if err := r.Adopt(fresh); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReplayJournal(context.Background(), remote); err != nil {
		t.Fatalf("replay after a push that finished between the clone and the adopt: %v (tracking ref = %s, the old store's head %s)", err, r.RemoteTip(), head)
	}
}

// The same window for a fetch: one that started on the old store finishes
// after a clone was made again into the same directory and before Adopt.
// It must not move the fresh clone's tracking ref to a tip that clone does
// not hold, or the replay that follows fails on every retry.
func TestAFetchThatFinishesBetweenTheCloneAndTheAdoptLeavesTheFreshCloneAlone(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	jpath := filepath.Join(t.TempDir(), "board.json")
	r, dir := journalClone(t, remote, jpath, 0)
	commitFile(t, r, "update", "cards/a/1/A1.md", "---\ntitle: a\nprogress: 80\n---\n")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	fresh, err := Clone(context.Background(), filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault()), remote, Options{Committer: serverID, Dir: dir, Journal: jpath}, 0)
	if err != nil {
		t.Fatal(err)
	}
	other := cloneFull(t, remote)
	commitFile(t, other, "other", "cards/c/3/C3.md", "---\ntitle: c\n---\n")
	if err := other.Push(context.Background(), remote); err != nil {
		t.Fatal(err)
	}
	// The old store's fetch finishes now, through its own storer.
	_, _, _ = r.Fetch(context.Background(), remote)
	if err := r.Adopt(fresh); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReplayJournal(context.Background(), remote); err != nil {
		t.Fatalf("replay after a fetch that finished between the clone and the adopt: %v (tracking ref = %s)", err, r.RemoteTip())
	}
	if got := mustRead(t, r, "cards/a/1/A1.md"); !strings.Contains(got, "progress: 80") {
		t.Fatalf("the journal's write is not on the adopted clone:\n%s", got)
	}
}

// And for a deepen, which writes a pack and the shallow list: through the
// old storer they land in the fresh clone's directory, which then names
// boundaries its own storer cannot read, and its history fails to walk
// until a restart.
func TestADeepenThatFinishesBetweenTheCloneAndTheAdoptLeavesTheFreshCloneAlone(t *testing.T) {
	remote, hs := bareRemote(t, 30)
	dir := t.TempDir()
	opts := Options{Committer: serverID, Dir: dir}
	r, err := Clone(context.Background(), filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault()), remote, opts, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	fresh, err := Clone(context.Background(), filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault()), remote, opts, 1)
	if err != nil {
		t.Fatal(err)
	}
	// The old store's deepen finishes now, through its own storer.
	_ = r.DeepenSince(context.Background(), remote, time.Date(2026, 1, 20, 0, 0, 0, 0, time.UTC))
	if err := r.Adopt(fresh); err != nil {
		t.Fatal(err)
	}
	if _, err := r.CardLog("A1", 0); err != nil {
		t.Fatalf("the card log after a deepen that finished between the clone and the adopt: %v", err)
	}
	if _, err := r.groupLandedSince("group-1", time.Date(2026, 1, 30, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("a rerun's look for its group: %v", err)
	}
	if r.Head() != hs[29] {
		t.Fatalf("head %s, want the remote tip %s", r.Head(), hs[29])
	}
}

// A deepen whose pack still landed in a clone made again in the directory —
// a cleaner that removed the files but kept the directories, and a whole
// clone during one transfer — leaves that clone's shallow list alone: the
// list is checked against the store, not only the pack.
func TestAShallowListFromAReplacedStoreIsNotWritten(t *testing.T) {
	remote, hs := bareRemote(t, 30)
	dir := t.TempDir()
	opts := Options{Committer: serverID, Dir: dir}
	r, err := Clone(context.Background(), filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault()), remote, opts, 1)
	if err != nil {
		t.Fatal(err)
	}
	gen := r.gen.Load()
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := Clone(context.Background(), filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault()), remote, opts, 1); err != nil {
		t.Fatal(err)
	}
	shallow := filepath.Join(dir, "shallow")
	before, err := os.ReadFile(shallow)
	if err != nil {
		t.Fatal(err)
	}
	r.packMu.Lock()
	err = r.applyShallows(gen, []plumbing.Hash{hs[20]}, []plumbing.Hash{hs[29]})
	r.packMu.Unlock()
	if !errors.Is(err, ErrStoreLost) {
		t.Fatalf("shallow list written through a replaced store: %v, want ErrStoreLost", err)
	}
	if after, _ := os.ReadFile(shallow); string(after) != string(before) {
		t.Fatalf("the fresh clone's shallow list changed:\n%s\nwant\n%s", after, before)
	}
}

// A transfer the old store was still receiving when the directory was cloned
// again fails, and the cleanup after it must not remove the temporary packs
// of the clone being made there.
func TestAFailedTransferOnAReplacedStoreLeavesTheFreshClonesPacksAlone(t *testing.T) {
	remote, _ := newTestRemote(t)
	seedRemote(t, remote)
	r, dir := cloneOnDisk(t, remote)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := Clone(context.Background(), filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault()), remote, Options{Committer: serverID, Dir: dir}, 0); err != nil {
		t.Fatal(err)
	}
	inFlight := filepath.Join(dir, "objects", "pack", "tmp_pack_fresh")
	if err := os.WriteFile(inFlight, []byte("the fresh clone's pack, still arriving"), 0o600); err != nil {
		t.Fatal(err)
	}

	truncated := strings.NewReader("PACK\x00\x00\x00\x02\x00\x00\x00\x05\x95\x0a")
	if err := r.storePack(truncated); err == nil {
		t.Fatal("a truncated pack was accepted")
	}
	if _, err := os.Stat(inFlight); err != nil {
		t.Fatalf("the old store's failed transfer removed the fresh clone's temporary pack: %v", err)
	}
}
