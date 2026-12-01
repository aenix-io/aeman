package server

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5/storage/memory"

	"github.com/aenix-io/aeman/pkg/board"
	"github.com/aenix-io/aeman/pkg/gitstore"
)

// The clones live in --data, a cache; the commits the remote has not seen
// also live in a journal under --state, which the system does not clean.
// A start that finds the clone gone clones afresh and replays the journal;
// one that finds it damaged removes it instead of keeping a copy, when the
// journal was written at the clone's head and so holds all it has not pushed.

const cardOnePath = "cards/a/1/01JB4K2E7QZMX3R8V0N5T9WYA1.md"

func journalConfig(t *testing.T, remote gitstore.Remote) *GitConfig {
	t.Helper()
	return &GitConfig{Repos: []RepoSpec{{Name: "board", URL: remote.URL}}, DataDir: t.TempDir(), StateDir: t.TempDir(),
		Committer: gitstore.Identity{Name: "aeman", Email: "aeman@test"}}
}

// remoteFile reads one file from what the remote holds now.
func remoteFile(t *testing.T, remote gitstore.Remote, path string) string {
	t.Helper()
	r, err := gitstore.Clone(context.Background(), memory.NewStorage(), remote, gitstore.Options{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	data, err := r.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// startWithUnpushedWrite opens the backend, sets card "one" to 55 and stops
// with that commit unpushed.
func startWithUnpushedWrite(t *testing.T, cfg *GitConfig) {
	t.Helper()
	startWithUnpushedWrites(t, cfg, 55)
}

// startWithUnpushedWrites sets card "one" to each value in turn, one commit
// each, and stops with them all unpushed.
func startWithUnpushedWrites(t *testing.T, cfg *GitConfig, values ...int) {
	t.Helper()
	gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	gb.be.git.pushDelay = 0
	for _, v := range values {
		ctx := withAction(board.WithActor(context.Background(), "alice"), gitstore.NewID(time.Now()), "progress")
		bd, err := gb.be.LoadBoard(ctx, gb.board)
		if err != nil {
			t.Fatal(err)
		}
		if err := gb.be.SetProgress(ctx, bd, cardByTitle(bd, "one"), v); err != nil {
			t.Fatal(err)
		}
		waitQueue(t, gb.be)
	}
	if n, _ := gb.be.git.primary().Unpushed(); n != len(values) {
		t.Fatalf("unpushed = %d, want the %d writes unpushed", n, len(values))
	}
	if err := gb.Close(); err != nil {
		t.Fatal(err)
	}
}

func progressOfOne(t *testing.T, gb *GitBackend) int {
	t.Helper()
	bd, err := gb.be.LoadBoard(context.Background(), gb.board)
	if err != nil {
		t.Fatal(err)
	}
	return cardByTitle(bd, "one").Progress
}

// The case the journal is for: the process stopped with a write unpushed,
// and the cache was cleaned before it started again.
func TestAStartReplaysTheJournalWhenTheCloneIsGone(t *testing.T) {
	remote := gitRemote(t)
	seedGitRemote(t, remote)
	cfg := journalConfig(t, remote)
	startWithUnpushedWrite(t, cfg)
	if err := os.RemoveAll(cfg.DataDir); err != nil {
		t.Fatal(err)
	}

	logs := &lockedBuffer{}
	gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gb.Close() })
	if got := progressOfOne(t, gb); got != 55 {
		t.Fatalf("progress after the start = %d, want the journalled 55", got)
	}
	if !strings.Contains(logs.String(), "replayed=1") {
		t.Fatalf("the start does not say it replayed the journal:\n%s", logs.String())
	}
	if err := gb.be.syncNow(context.Background(), storeKey(gb.board)); err != nil {
		t.Fatal(err)
	}
	if got := remoteFile(t, remote, cardOnePath); !strings.Contains(got, "progress: 55") {
		t.Fatalf("the journalled write did not reach the remote:\n%s", got)
	}
}

// A damaged clone used to be renamed aside and kept, one copy per damage,
// because it might hold the only copy of an unpushed commit. When the
// journal was written at its head it does not: it is removed, and the
// journal brings the commit back.
func TestADamagedCloneIsRemovedOnceTheJournalKeepsItsCommits(t *testing.T) {
	remote := gitRemote(t)
	seedGitRemote(t, remote)
	cfg := journalConfig(t, remote)
	startWithUnpushedWrite(t, cfg)
	live := filepath.Join(cfg.DataDir, "repos", "board")
	if err := os.Remove(filepath.Join(live, "HEAD")); err != nil {
		t.Fatal(err)
	}

	gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gb.Close() })
	if aside, _ := filepath.Glob(filepath.Join(cfg.DataDir, "repos", "board.lost-*")); len(aside) != 0 {
		t.Fatalf("set aside = %v, want the damaged clone removed", aside)
	}
	if got := progressOfOne(t, gb); got != 55 {
		t.Fatalf("progress after the start = %d, want the journalled 55", got)
	}
}

// A run that keeps no journal — an older version rolled back to — commits
// past the head the journal was written at. A damaged clone then holds a
// commit the journal lacks, and is set aside however long a journal has
// been kept for its directory.
func TestADamagedCloneARunWithoutTheJournalCommittedToIsSetAside(t *testing.T) {
	remote := gitRemote(t)
	seedGitRemote(t, remote)
	cfg := journalConfig(t, remote)
	startWithUnpushedWrite(t, cfg)
	live := filepath.Join(cfg.DataDir, "repos", "board")
	commitUnpushed(t, live)
	if err := os.Remove(filepath.Join(live, "HEAD")); err != nil {
		t.Fatal(err)
	}

	gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gb.Close() })
	if aside, _ := filepath.Glob(filepath.Join(cfg.DataDir, "repos", "board.lost-*")); len(aside) != 1 {
		t.Fatalf("set aside = %v, want the clone with the unjournalled commit kept", aside)
	}
}

// A clone damaged before any start kept a journal for its directory may
// hold commits no journal has: it is still set aside.
func TestADamagedCloneFromBeforeTheJournalIsStillSetAside(t *testing.T) {
	remote := gitRemote(t)
	seedGitRemote(t, remote)
	cfg := journalConfig(t, remote)
	state := cfg.StateDir
	cfg.StateDir = ""
	live, _ := stoppedCloneWithUnpushedCommit(t, cfg)
	if err := os.Remove(filepath.Join(live, "refs", "heads", "main")); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(live, "packed-refs"))

	cfg.StateDir = state
	gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gb.Close() })
	if aside, _ := filepath.Glob(filepath.Join(cfg.DataDir, "repos", "board.lost-*")); len(aside) != 1 {
		t.Fatalf("set aside = %v, want the pre-journal clone kept", aside)
	}
}

// Two data directories keep separate journals under one state directory,
// and a start names the journals that are not its own: they may hold
// writes of a run that is not coming back.
func TestAStartNamesTheJournalsOfOtherDataDirectories(t *testing.T) {
	remote := gitRemote(t)
	seedGitRemote(t, remote)
	other := journalConfig(t, remote)
	startWithUnpushedWrite(t, other)

	cfg := journalConfig(t, remote)
	cfg.StateDir = other.StateDir
	logs := &lockedBuffer{}
	gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gb.Close() })
	if got := progressOfOne(t, gb); got != 40 {
		t.Fatalf("progress = %d: another data directory's journal was replayed here", got)
	}
	out := logs.String()
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, other.DataDir) {
		t.Fatalf("the other directory's journal is not named:\n%s", out)
	}
}

// A journal with every write pushed holds nothing to warn about.
func TestAStartDoesNotNameAnEmptyJournalOfAnotherDataDirectory(t *testing.T) {
	remote := gitRemote(t)
	seedGitRemote(t, remote)
	other := journalConfig(t, remote)
	first, err := OpenGitBackend(other, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	cfg := journalConfig(t, remote)
	cfg.StateDir = other.StateDir
	logs := &lockedBuffer{}
	gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gb.Close() })
	if out := logs.String(); strings.Contains(out, other.DataDir) {
		t.Fatalf("an empty journal of another directory is named:\n%s", out)
	}
}

// A fresh clone whose replay never ran — the process stopped between the
// clone and the replay — is reopened by the next start, and the replay is
// done then: the journal is not mistaken for one the clone already covers.
func TestAReplayCutShortIsFinishedByTheNextStart(t *testing.T) {
	remote := gitRemote(t)
	seedGitRemote(t, remote)
	cfg := journalConfig(t, remote)
	startWithUnpushedWrite(t, cfg)
	if err := os.RemoveAll(cfg.DataDir); err != nil {
		t.Fatal(err)
	}
	state := cfg.StateDir
	cfg.StateDir = "" // a start that cloned and stopped before its replay
	gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	_ = gb.Close()

	cfg.StateDir = state
	gb, err = OpenGitBackend(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gb.Close() })
	if got := progressOfOne(t, gb); got != 55 {
		t.Fatalf("progress = %d, want the journalled 55", got)
	}
}

// The state directory is the copy that outlives the cache. Inside the data
// directory, a cleaner that removes one removes both, so a start says so.
func TestAStartWarnsAboutAStateDirectoryInsideTheDataDirectory(t *testing.T) {
	remote := gitRemote(t)
	seedGitRemote(t, remote)
	cfg := journalConfig(t, remote)
	cfg.StateDir = filepath.Join(cfg.DataDir, "state")
	logs := &lockedBuffer{}
	gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gb.Close() })
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "inside the data directory") {
		t.Fatalf("no warning about the state directory inside the data directory:\n%s", logs.String())
	}
}

// A reopened clone with unpushed commits, whose remote moved meanwhile, is
// refreshed by a rebase that gives those commits new hashes. The journal is
// replayed before that, while its hashes still name them, so nothing is
// recorded twice.
func TestAReopenedCloneIsNotGivenItsOwnCommitsAgain(t *testing.T) {
	remote := gitRemote(t)
	seedGitRemote(t, remote)
	cfg := journalConfig(t, remote)
	startWithUnpushedWrites(t, cfg, 55, 66)
	other, err := gitstore.Clone(context.Background(), memory.NewStorage(), remote, gitstore.Options{Committer: gitstore.Identity{Name: "o", Email: "o@x"}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Commit(gitstore.Action{Name: "other", Actor: "bob", Summary: "x"}, []gitstore.FileWrite{
		{Path: "cards/b/2/01JB4K2E7QZMX3R8V0N5T9WYB2.md", Data: []byte("---\ntitle: two\nteam: portal\nzone: red\nrank: b\ncreated: 2026-08-26T09:15:03Z\n---\n")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := other.Push(context.Background(), remote); err != nil {
		t.Fatal(err)
	}

	gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gb.Close() })
	if n, _ := gb.be.git.primary().Unpushed(); n != 2 {
		t.Fatalf("unpushed after the start = %d, want the two writes, not them again", n)
	}
	if got := progressOfOne(t, gb); got != 66 {
		t.Fatalf("progress = %d, want the last write's 66", got)
	}
}

// A clone that holds unpushed commits and no journal — an older aeman's, or
// one whose push kept failing — gets a journal at its first start, so a
// later cleaner that damages the clone loses nothing when it is removed.
func TestAStartJournalsTheUnpushedCommitsOfACloneWithoutAJournal(t *testing.T) {
	remote := gitRemote(t)
	seedGitRemote(t, remote)
	cfg := journalConfig(t, remote)
	state := cfg.StateDir
	cfg.StateDir = ""
	startWithUnpushedWrite(t, cfg)

	cfg.StateDir = state
	gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gb.Close() })
	data, err := os.ReadFile(filepath.Join(journalDir(cfg.StateDir, cfg.DataDir), "board.json"))
	if err != nil {
		t.Fatalf("no journal after the start: %v", err)
	}
	if !strings.Contains(string(data), "progress") {
		t.Fatalf("the journal does not hold the clone's unpushed write: %s", data)
	}
}

// A state directory nobody chose — the default under a home that cannot be
// written, a read-only root — does not stop a start that ran before there
// was one: it serves without a journal and says so. One that was asked for
// and cannot be made does stop it.
func TestAStateDirectoryThatCannotBeMadeStopsOnlyWhenAskedFor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not stop a mkdir on Windows")
	}
	remote := gitRemote(t)
	seedGitRemote(t, remote)
	locked := t.TempDir()
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	cfg := journalConfig(t, remote)
	cfg.StateDir = filepath.Join(locked, "state")
	cfg.StateDirIsDefault = true
	logs := &lockedBuffer{}
	gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatalf("a default state directory that cannot be made stopped the start: %v", err)
	}
	_ = gb.Close()
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "without a journal") {
		t.Fatalf("the start does not say it runs without a journal:\n%s", logs.String())
	}

	cfg = journalConfig(t, remote)
	cfg.StateDir = filepath.Join(locked, "state")
	if gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
		_ = gb.Close()
		t.Fatal("an asked-for state directory that cannot be made was ignored")
	}
}

// A default state directory that could not even be named — no home, no
// XDG_STATE_HOME — leaves the server without a journal, and says so.
func TestAStartWithNoDefaultStateDirectorySaysItKeepsNoJournal(t *testing.T) {
	remote := gitRemote(t)
	seedGitRemote(t, remote)
	cfg := journalConfig(t, remote)
	cfg.StateDir = ""
	cfg.StateDirIsDefault = true
	logs := &lockedBuffer{}
	gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	_ = gb.Close()
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "without a journal") {
		t.Fatalf("the start does not say it runs without a journal:\n%s", logs.String())
	}
}
