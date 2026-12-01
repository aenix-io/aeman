package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage/memory"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aenix-io/aeman/pkg/board"
	"github.com/aenix-io/aeman/pkg/gitstore"
)

// lockedBuffer is a log sink the sync goroutine and the test can share.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// G90 — the data directory is a cache: the system may remove a clone, or
// the whole directory with its lock, while the process runs. The process
// takes the lock again, clones afresh, replays its journal and goes on;
// a write is never refused or rolled back for it. G91 is the one loss it
// cannot repair: another live process took the directory after it was
// removed, and only a restart gets it back.

func openLostTestBackend(t *testing.T, sync time.Duration, logs io.Writer) (*GitBackend, string) {
	t.Helper()
	gb, cfg := openLostTestBackendCfg(t, sync, logs)
	return gb, cfg.DataDir
}

func openLostTestBackendCfg(t *testing.T, sync time.Duration, logs io.Writer) (*GitBackend, *GitConfig) {
	t.Helper()
	remote := gitRemote(t)
	seedGitRemote(t, remote)
	cfg := journalConfig(t, remote)
	cfg.SyncInterval = sync
	gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	gb.be.git.pushDelay = 0 // tests push by hand
	t.Cleanup(func() { _ = gb.Close() })
	return gb, cfg
}

func progressCtx() context.Context {
	return withAction(board.WithActor(context.Background(), "alice"), "01JB4KA0M2P4R6T8V0X2Z4B6L1", "progress")
}

func setOne(t *testing.T, be *storeBackend, boardID string, progress int) {
	t.Helper()
	bd, err := be.LoadBoard(progressCtx(), boardID)
	if err != nil {
		t.Fatal(err)
	}
	if err := be.SetProgress(progressCtx(), bd, cardByTitle(bd, "one"), progress); err != nil {
		t.Fatal(err)
	}
	waitQueue(t, be)
}

// takeTheDirectory removes the data directory's lock file and has another
// process take a fresh one at the same path (G91).
func takeTheDirectory(t *testing.T, dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the lock is opened without sharing: the file cannot be removed while held")
	}
	if err := os.Remove(filepath.Join(dir, "lock")); err != nil {
		t.Fatal(err)
	}
	newcomer, err := lockDataDir(dir)
	if err != nil {
		t.Fatalf("the second process could not take the data dir: %v", err)
	}
	t.Cleanup(func() { _ = newcomer.Close() })
}

// G90 — a clone removed under the running process is restored by the sync
// tick, with no request needed. The operator reads one WARN per loss, and
// no ERROR: nothing needs their hands.
func TestARemovedCloneIsRestoredWithoutARestart(t *testing.T) {
	logs := &lockedBuffer{}
	gb, dir := openLostTestBackend(t, 10*time.Millisecond, logs)
	head := filepath.Join(dir, "repos", "board", "HEAD")
	if err := os.Remove(head); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the clone to be restored", func() bool {
		_, err := os.Stat(head)
		return err == nil && gb.StoreLost() == nil
	})
	time.Sleep(200 * time.Millisecond) // twenty more ticks to repeat it in

	out := logs.String()
	if strings.Contains(out, "level=ERROR") {
		t.Fatalf("a restored clone was logged as an error:\n%s", out)
	}
	if n := strings.Count(out, "restored"); n != 1 || !strings.Contains(out, "domain=board") {
		t.Fatalf("restore lines = %d, want exactly one naming the repository:\n%s", n, out)
	}
	if aside, _ := filepath.Glob(filepath.Join(dir, "repos", "board.lost-*")); len(aside) != 0 {
		t.Fatalf("set aside = %v: the journal keeps the commits, the copy is not needed", aside)
	}
	setOne(t, gb.be, gb.board, 55)
	if err := gb.be.syncNow(context.Background(), storeKey(gb.board)); err != nil {
		t.Fatalf("sync after the restore: %v", err)
	}
}

// G90 — what a cache cleaner does: the whole data directory, lock file
// included. The lock is taken again at the same path, so a second process
// is still refused it.
func TestARemovedDataDirectoryIsRestoredWithItsLock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the lock is opened without sharing: the directory cannot be removed while held")
	}
	gb, cfg := openLostTestBackendCfg(t, 0, io.Discard)
	if err := os.RemoveAll(cfg.DataDir); err != nil {
		t.Fatal(err)
	}

	setOne(t, gb.be, gb.board, 55)
	if err := gb.be.syncNow(context.Background(), storeKey(gb.board)); err != nil {
		t.Fatalf("sync after the directory was removed: %v", err)
	}
	if got := remoteFile(t, gitstore.Remote{URL: cfg.Repos[0].URL}, cardOnePath); !strings.Contains(got, "progress: 55") {
		t.Fatalf("the write did not reach the remote:\n%s", got)
	}
	if _, err := lockDataDir(cfg.DataDir); err == nil {
		t.Fatal("the restored directory is free for a second process")
	}
}

// G90 — a write committed and not pushed yet lived only in the clone. The
// journal brings it back onto the restored clone, and the push sends it.
func TestAnUnpushedWriteSurvivesItsCloneBeingRemoved(t *testing.T) {
	gb, cfg := openLostTestBackendCfg(t, 0, io.Discard)
	setOne(t, gb.be, gb.board, 55)
	if n, _ := gb.be.git.primary().Unpushed(); n != 1 {
		t.Fatalf("unpushed = %d, want 1", n)
	}
	if err := os.RemoveAll(cfg.DataDir); err != nil {
		t.Fatal(err)
	}

	if err := gb.be.syncNow(context.Background(), storeKey(gb.board)); err != nil {
		t.Fatalf("sync after the removal: %v", err)
	}
	if got := remoteFile(t, gitstore.Remote{URL: cfg.Repos[0].URL}, cardOnePath); !strings.Contains(got, "progress: 55") {
		t.Fatalf("the unpushed write was lost with its clone:\n%s", got)
	}
}

// G90 — a write already in the queue when the clone goes is not refused
// and not rolled back: the queue restores the store and runs it again. The
// card keeps the value the caller was told it has.
func TestAWriteQueuedAsTheCloneIsRemovedIsKept(t *testing.T) {
	gb, cfg := openLostTestBackendCfg(t, 0, io.Discard)
	be := gb.be
	bd, err := be.LoadBoard(progressCtx(), gb.board)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(cfg.DataDir); err != nil {
		t.Fatal(err)
	}
	// Past the doors: the queue meets the loss itself.
	if err := be.SetProgress(progressCtx(), bd, cardByTitle(bd, "one"), 55); err != nil {
		t.Fatal(err)
	}
	waitQueue(t, be)

	if got := progressOfOne(t, gb); got != 55 {
		t.Fatalf("progress = %d, want the queued 55 kept", got)
	}
	if err := be.syncNow(context.Background(), storeKey(gb.board)); err != nil {
		t.Fatal(err)
	}
	if got := remoteFile(t, gitstore.Remote{URL: cfg.Repos[0].URL}, cardOnePath); !strings.Contains(got, "progress: 55") {
		t.Fatalf("the queued write did not reach the remote:\n%s", got)
	}
}

// G90 — the board is one store over every domain. A domain whose clone is
// removed is restored on its own; the others keep their clones, and a
// write goes on landing.
func TestARemovedDomainIsRestoredAndTheOthersKeepTheirs(t *testing.T) {
	primary, closed := gitRemoteN(t, "board"), gitRemoteN(t, "closed")
	seedGitRemote(t, primary)
	seedClosedRemote(t, closed)
	cfg := &GitConfig{Repos: []RepoSpec{{Name: "board", URL: primary.URL}, {Name: "closed", URL: closed.URL}},
		DataDir: t.TempDir(), StateDir: t.TempDir()}
	gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	gb.be.git.pushDelay = 0
	t.Cleanup(func() { _ = gb.Close() })
	kept, err := os.Stat(filepath.Join(cfg.DataDir, "repos", "board", "HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(cfg.DataDir, "repos", "closed")); err != nil {
		t.Fatal(err)
	}

	setOne(t, gb.be, gb.board, 55)
	if err := gb.be.syncNow(context.Background(), storeKey(gb.board)); err != nil {
		t.Fatal(err)
	}
	if got := remoteFile(t, primary, cardOnePath); !strings.Contains(got, "progress: 55") {
		t.Fatalf("the write did not land beside a restored domain:\n%s", got)
	}
	now, err := os.Stat(filepath.Join(cfg.DataDir, "repos", "board", "HEAD"))
	if err != nil || !os.SameFile(kept, now) {
		t.Fatalf("the surviving domain was cloned again: %v", err)
	}
}

// G90 — a restore that cannot reach the remote is tried again, later and
// less often, not given up for good: the remote coming back is enough.
func TestARestoreThatFailsIsRetriedNotLatched(t *testing.T) {
	logs := &lockedBuffer{}
	gb, cfg := openLostTestBackendCfg(t, 0, logs)
	url := cfg.Repos[0].URL
	remote := gitTestRemotes[url]
	delete(gitTestRemotes, url)
	if err := os.RemoveAll(cfg.DataDir); err != nil {
		t.Fatal(err)
	}

	err := gb.be.git.storeLost()
	if err == nil || gb.be.git.latched() != nil {
		t.Fatalf("restore with the remote away: err=%v latched=%v, want an error and no latch", err, gb.be.git.latched())
	}
	if again := gb.be.git.storeLost(); again == nil || gb.be.git.retryAt.IsZero() {
		t.Fatal("the second call did not wait out the backoff")
	}
	if _, err := gb.be.loadRestoring(context.Background(), gb.board); !errors.Is(err, errDataDirLost) {
		t.Fatalf("a cold read of a clone that could not be restored = %v, want errDataDirLost", err)
	}
	if pub := gb.StoreLost(); pub == nil || strings.Contains(pub.Error(), "restart") {
		t.Fatalf("StoreLost() while restoring = %v, want a reason that is not a restart", pub)
	}

	gitTestRemotes[url] = remote
	gb.be.git.lostMu.Lock()
	gb.be.git.retryAt = time.Time{}
	gb.be.git.lostMu.Unlock()
	if err := gb.be.git.storeLost(); err != nil {
		t.Fatalf("restore once the remote is back: %v", err)
	}
	if !strings.Contains(logs.String(), "level=ERROR") {
		t.Fatalf("a failed restore was not logged as an error:\n%s", logs.String())
	}
}

// G91 — the lock file lives in the data directory, so removing the
// directory lets a second process start, clone into the same path and take
// a fresh lock. The first one's clone then has a HEAD again, so the HEAD
// check alone would let it write into the newcomer's clone. It is refused,
// for good, said once at ERROR: the queue, the direct writes, the sync and
// the maintenance alike.
func TestAWriteIsRefusedOnceAnotherProcessTookTheDirectory(t *testing.T) {
	logs := &lockedBuffer{}
	gb, dir := openLostTestBackend(t, 0, logs)
	be := gb.be
	bd, err := be.LoadBoard(progressCtx(), gb.board)
	if err != nil {
		t.Fatal(err)
	}
	head := be.git.primary().Head()
	takeTheDirectory(t, dir)

	_ = be.SetProgress(progressCtx(), bd, cardByTitle(bd, "one"), 55)
	waitQueue(t, be)
	if got := be.git.primary().Head(); got != head {
		t.Fatalf("a write landed in a data directory another process now owns: head %s → %s", head, got)
	}
	if err := gb.StoreLost(); err == nil || !strings.Contains(err.Error(), "restart required") || strings.Contains(err.Error(), dir) {
		t.Fatalf("StoreLost() = %v, want the restart reason without the data path", err)
	}
	if err := be.syncNow(context.Background(), storeKey(gb.board)); !errors.Is(err, errDataDirTaken) {
		t.Fatalf("syncNow = %v, want errDataDirTaken", err)
	}
	if _, err := be.CreateCard(progressCtx(), bd, board.CreateInput{Title: board.SprintStateTitle, Team: "newteam"}); !errors.Is(err, errDataDirTaken) {
		t.Fatalf("a direct create = %v, want errDataDirTaken", err)
	}
	if _, err := be.maintainNow(context.Background(), storeKey(gb.board)); !errors.Is(err, errDataDirTaken) {
		t.Fatalf("maintenance = %v, want errDataDirTaken", err)
	}
	if got := be.git.primary().Head(); got != head {
		t.Fatalf("a direct write landed in a data directory another process now owns: head %s → %s", head, got)
	}
	if _, err := be.loadRestoring(context.Background(), gb.board); !errors.Is(err, errDataDirTaken) {
		t.Fatalf("a cold read of a directory another process took = %v, want errDataDirTaken", err)
	}
	if n := strings.Count(logs.String(), "level=ERROR"); n != 1 {
		t.Fatalf("ERROR lines = %d, want exactly one:\n%s", n, logs.String())
	}
}

// G91 — a push never goes through the store check, and the shutdown's
// drain would push from a clone that is now another process's. The sync
// refuses before it pushes anything.
func TestADrainDoesNotPushFromADirectoryAnotherProcessTook(t *testing.T) {
	remote := gitRemote(t)
	seedGitRemote(t, remote)
	dir := t.TempDir()
	lock, err := lockDataDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() })
	repo, err := gitstore.Clone(context.Background(), memory.NewStorage(), remote, gitstore.Options{Committer: gitstore.Identity{Name: "aeman", Email: "a@x"}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	be := newGitBackend(newBoardStore(), []gitDomain{{Domain: gitstore.Domain{Name: "board", Repo: repo}, remote: remote}},
		gitOptions{Lock: lock, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	setOne(t, be, "acme", 55)
	if n, _ := repo.Unpushed(); n != 1 {
		t.Fatalf("unpushed before the removal = %d, want 1", n)
	}

	takeTheDirectory(t, dir)
	if err := be.syncNowWaiting(context.Background(), "acme"); !errors.Is(err, errDataDirTaken) {
		t.Fatalf("drain from a taken data dir = %v, want errDataDirTaken", err)
	}
	if n, _ := repo.Unpushed(); n != 1 {
		t.Fatalf("unpushed after the refused drain = %d, want the commit still unpushed", n)
	}
}

// #324 — once the directory is another process's, the hourly maintenance
// pass is skipped like the sync tick, instead of warning every hour.
func TestMaintenanceIsQuietOnceAnotherProcessTookTheDirectory(t *testing.T) {
	logs := &lockedBuffer{}
	gb, dir := openLostTestBackend(t, 0, logs)
	if _, err := gb.be.LoadBoard(context.Background(), gb.board); err != nil {
		t.Fatal(err)
	}
	takeTheDirectory(t, dir)
	_ = gb.be.git.storeLost()

	gb.be.maintainPass(context.Background())
	gb.be.maintainPass(context.Background())
	if strings.Contains(logs.String(), "msg=maintenance") {
		t.Fatalf("maintenance warned on a directory it can never use again:\n%s", logs.String())
	}
}

// G90 — /api/healthz stays 200 through a restore: the process repairs it,
// and a liveness probe that restarted it would only start the restore over.
// G91 answers 503, since a restart is then the only way back. The endpoint
// needs no login, so the reason names no path.
func TestHealthzAnswersARestoredStoreAndATakenOne(t *testing.T) {
	remote := gitRemote(t)
	seedGitRemote(t, remote)
	dir := t.TempDir()
	srv, err := New(Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Git: &GitConfig{Repos: []RepoSpec{{Name: "board", URL: remote.URL}}, DataDir: dir, StateDir: t.TempDir(),
			Committer: gitstore.Identity{Name: "aeman", Email: "aeman@test"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	if err := os.Remove(filepath.Join(dir, "repos", "board", "HEAD")); err != nil {
		t.Fatal(err)
	}
	if err := srv.gitBE.refuseLost(); err != nil {
		t.Fatalf("the door did not restore the store: %v", err)
	}
	if rec := do(t, srv, "GET", "/api/healthz", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ok"`) ||
		strings.Contains(rec.Body.String(), "restartRequired") {
		t.Fatalf("health after the restore: %d %s", rec.Code, rec.Body.String())
	}

	takeTheDirectory(t, dir)
	_ = srv.gitBE.refuseLost()
	rec := do(t, srv, "GET", "/api/healthz", "")
	body := rec.Body.String()
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(body, `"storeLost":"`) || !strings.Contains(body, `"restartRequired":true`) {
		t.Fatalf("health with the directory taken = %d %s, want 503 and the reason", rec.Code, body)
	}
	if strings.Contains(body, dir) {
		t.Fatalf("health discloses the data path %s: %s", dir, body)
	}
}

// G90 — a REST write that arrives after the clone was removed is not
// refused: the door restores the store before the write is applied.
func TestARESTWriteAfterTheCloneWasRemovedLands(t *testing.T) {
	remote := gitRemote(t)
	seedGitRemote(t, remote)
	srv := gitModeServer(t, remote)
	uid := cardUID(t, srv, "tester", "one")
	if err := os.RemoveAll(filepath.Join(srv.gitCfg.DataDir, "repos", "board")); err != nil {
		t.Fatal(err)
	}
	if rec := do(t, srv, "PATCH", "/api/v1/cards/"+uid, `{"progress":55}`); rec.Code != http.StatusOK {
		t.Fatalf("PATCH after the removal = %d %s, want 200", rec.Code, rec.Body.String())
	}
	waitQueue(t, srv.gitBE)
	if got := do(t, srv, "GET", "/api/v1/cards/"+uid, ""); !strings.Contains(got.Body.String(), `"progress":55`) {
		t.Fatalf("the write is not on the board: %s", got.Body.String())
	}
}

// G91 — a REST write on a directory another process took is refused at
// the door, before anything is applied: a 2xx the drain later rolls back
// tells the caller a change was kept that never was.
func TestARESTWriteIsRefusedAtTheDoorOnceTheDirectoryIsTaken(t *testing.T) {
	remote := gitRemote(t)
	seedGitRemote(t, remote)
	srv := gitModeServer(t, remote)
	uid := cardUID(t, srv, "tester", "one")
	takeTheDirectory(t, srv.gitCfg.DataDir)
	rec := do(t, srv, "PATCH", "/api/v1/cards/"+uid, `{"progress":55}`)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"storeLost"`) {
		t.Fatalf("PATCH with the directory taken = %d %s, want 503 storeLost", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("Content-Type = %q, want application/problem+json", ct)
	}
	if strings.Contains(rec.Body.String(), srv.gitCfg.DataDir) {
		t.Fatalf("the refusal discloses the data path: %s", rec.Body.String())
	}
	got := do(t, srv, "GET", "/api/v1/cards/"+uid, "")
	if got.Code != http.StatusOK || strings.Contains(got.Body.String(), `"progress":55`) {
		t.Fatalf("the refused write reached the board: %d %s", got.Code, got.Body.String())
	}
}

// G91 — an MCP tool call is refused the same way, as a tool error the agent
// reads, and the tool never runs.
func TestAnMCPToolCallIsRefusedOnceTheDirectoryIsTaken(t *testing.T) {
	gb, dir := openLostTestBackend(t, 0, io.Discard)
	takeTheDirectory(t, dir)
	ran := false
	h := gb.MCPActionMiddleware()(func(context.Context, string, mcp.Request) (mcp.Result, error) {
		ran = true
		return &mcp.CallToolResult{}, nil
	})
	res, err := h(context.Background(), "tools/call", &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "update_card"}})
	if err != nil {
		t.Fatalf("a refused tool call is a tool error, not a protocol error: %v", err)
	}
	if ran {
		t.Fatal("the tool ran with the directory taken")
	}
	r, ok := res.(*mcp.CallToolResult)
	if !ok || !r.IsError || len(r.Content) == 0 {
		t.Fatalf("result = %#v, want an error result", res)
	}
	text, _ := r.Content[0].(*mcp.TextContent)
	if text == nil || !strings.Contains(text.Text, "restart required") || strings.Contains(text.Text, dir) {
		t.Fatalf("error text = %#v, want the fixed reason without the data path", r.Content[0])
	}
}

// A write queued as the clone goes, with a restore that cannot reach the
// remote, is not rolled back: the caller was told it was kept. The group
// waits at the head of its queue while the restore waits out its pause, and
// lands once the remote is back.
func TestAQueuedWriteWaitsForARestoreThatCannotReachTheRemote(t *testing.T) {
	gb, cfg := openLostTestBackendCfg(t, 0, io.Discard)
	be := gb.be
	bd, err := be.LoadBoard(progressCtx(), gb.board)
	if err != nil {
		t.Fatal(err)
	}
	url := cfg.Repos[0].URL
	remote := gitTestRemotes[url]
	delete(gitTestRemotes, url)
	t.Cleanup(func() { gitTestRemotes[url] = remote })
	if err := os.RemoveAll(cfg.DataDir); err != nil {
		t.Fatal(err)
	}

	if err := be.SetProgress(progressCtx(), bd, cardByTitle(bd, "one"), 55); err != nil {
		t.Fatal(err)
	}
	time.Sleep(coalesceWindow + time.Second) // the group has run and met the loss
	e := be.store.entry(storeKey(gb.board))
	e.mu.Lock()
	waiting := e.unsynced()
	e.mu.Unlock()
	if waiting != 1 {
		t.Fatalf("writes waiting with the remote away = %d, want the accepted one kept", waiting)
	}

	gitTestRemotes[url] = remote
	be.git.lostMu.Lock()
	be.git.retryAt = time.Time{}
	be.git.lostMu.Unlock()
	waitQueue(t, be)
	if got := progressOfOne(t, gb); got != 55 {
		t.Fatalf("progress once the remote is back = %d, want the kept 55", got)
	}
	if err := be.syncNow(context.Background(), storeKey(gb.board)); err != nil {
		t.Fatal(err)
	}
	if got := remoteFile(t, gitstore.Remote{URL: url}, cardOnePath); !strings.Contains(got, "progress: 55") {
		t.Fatalf("the kept write did not reach the remote:\n%s", got)
	}
}

// A write queued while a restored clone still waits to replay its journal —
// the remote went away between the clone and the deepen the replay needs —
// is refused by the store until the replay is done, and waits for it like a
// restore: the replay that finally lands is the restore finishing, and the
// group runs again rather than being rolled back. The write goes past the
// doors, as one the queue had accepted before the loss: a door would refuse
// it while the journal waits.
func TestAQueuedWriteWaitsForAJournalReplayLeftPending(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	remoteDir := filepath.Join(t.TempDir(), "remote.git")
	if out, err := exec.Command("git", "init", "--bare", "-q", "-b", "main", remoteDir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	remote := gitstore.Remote{URL: remoteDir}
	seedGitRemote(t, remote)
	cfg := &GitConfig{Repos: []RepoSpec{{Name: "board", URL: remoteDir}}, DataDir: t.TempDir(), StateDir: t.TempDir(),
		Committer: gitstore.Identity{Name: "aeman", Email: "aeman@test"}}
	gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	gb.be.git.pushDelay = 0
	t.Cleanup(func() { _ = gb.Close() })
	be := gb.be
	setOne(t, be, gb.board, 40)
	if err := be.syncNow(context.Background(), storeKey(gb.board)); err != nil {
		t.Fatal(err)
	}
	setOne(t, be, gb.board, 55) // unpushed: lives in the journal
	d := &be.git.domains[0]
	if err := os.RemoveAll(d.restore.dir); err != nil {
		t.Fatal(err)
	}
	fresh, _, err := cloneOrOpen(d.restore.dir, d.remote, d.restore.opts, d.restore.url, be.git.log)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Repo.Adopt(fresh); err != nil {
		t.Fatal(err)
	}
	away := remoteDir + ".away"
	if err := os.Rename(remoteDir, away); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Rename(away, remoteDir) })

	bd, err := be.LoadBoard(progressCtx(), gb.board)
	if err != nil {
		t.Fatal(err)
	}
	if err := be.SetProgress(progressCtx(), bd, cardByTitle(bd, "one"), 66); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the group to meet the pending journal", func() bool { return be.git.restoreFailed.Load() })
	e := be.store.entry(storeKey(gb.board))
	e.mu.Lock()
	waiting := e.unsynced()
	e.mu.Unlock()
	if waiting != 1 {
		t.Fatalf("writes waiting with the journal pending = %d, want the accepted one kept", waiting)
	}

	if err := os.Rename(away, remoteDir); err != nil {
		t.Fatal(err)
	}
	be.git.lostMu.Lock()
	be.git.retryAt = time.Time{}
	be.git.lostMu.Unlock()
	waitQueue(t, be)
	if got := progressOfOne(t, gb); got != 66 {
		t.Fatalf("progress once the journal is replayed = %d, want the kept 66", got)
	}
	if err := be.syncNow(context.Background(), storeKey(gb.board)); err != nil {
		t.Fatal(err)
	}
	if got := remoteFile(t, remote, cardOnePath); !strings.Contains(got, "progress: 66") {
		t.Fatalf("the kept write did not reach the remote:\n%s", got)
	}
}

// A group that meets a lost store again after every restore is given up
// after restoreRetries, not run forever.
func TestAWriteThatKeepsMeetingALostStoreIsGivenUp(t *testing.T) {
	gb, cfg := openLostTestBackendCfg(t, 0, io.Discard)
	be := gb.be
	bd, err := be.LoadBoard(progressCtx(), gb.board)
	if err != nil {
		t.Fatal(err)
	}
	restored := be.git.onRestored
	restores := 0
	be.git.onRestored = func() {
		restored()
		restores++
		_ = os.RemoveAll(filepath.Join(cfg.DataDir, "repos", "board"))
	}
	if err := os.RemoveAll(filepath.Join(cfg.DataDir, "repos", "board")); err != nil {
		t.Fatal(err)
	}

	if err := be.SetProgress(progressCtx(), bd, cardByTitle(bd, "one"), 55); err != nil {
		t.Fatal(err)
	}
	waitQueue(t, be)
	if restores != restoreRetries+1 {
		t.Fatalf("restores = %d, want the first and %d retries", restores, restoreRetries)
	}
}

// A journal that cannot be written refuses the commit (G98): the write
// fails, and the operator reads why in the log, since the clients' error
// frame is all the queue says otherwise.
func TestAWriteWhoseJournalCannotBeWrittenFailsLoudly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not stop a write on Windows")
	}
	logs := &lockedBuffer{}
	gb, cfg := openLostTestBackendCfg(t, 0, logs)
	jdir := journalDir(cfg.StateDir, cfg.DataDir)
	if err := os.Chmod(jdir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(jdir, 0o700) })

	setOne(t, gb.be, gb.board, 55)
	if n, _ := gb.be.git.primary().Unpushed(); n != 0 {
		t.Fatalf("unpushed = %d: a commit landed that the journal does not hold", n)
	}
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "journal") {
		t.Fatalf("the refused write is not in the log:\n%s", logs.String())
	}
}

// A restore whose replay fails half way — the journal cannot be rewritten
// after it — is retried, and the retry finishes it on the reopened clone:
// the write reaches the remote.
func TestARestoreWhoseReplayFailedIsFinishedByTheRetry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not stop a write on Windows")
	}
	gb, cfg := openLostTestBackendCfg(t, 0, io.Discard)
	setOne(t, gb.be, gb.board, 55)
	jdir := journalDir(cfg.StateDir, cfg.DataDir)
	if err := os.Chmod(jdir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(jdir, 0o700) })
	if err := os.RemoveAll(cfg.DataDir); err != nil {
		t.Fatal(err)
	}
	if err := gb.be.git.storeLost(); err == nil {
		t.Fatal("the restore succeeded with a journal it cannot rewrite")
	}

	if err := os.Chmod(jdir, 0o700); err != nil {
		t.Fatal(err)
	}
	gb.be.git.lostMu.Lock()
	gb.be.git.retryAt = time.Time{}
	gb.be.git.lostMu.Unlock()
	if err := gb.be.syncNow(context.Background(), storeKey(gb.board)); err != nil {
		t.Fatalf("sync after the retry: %v", err)
	}
	if got := remoteFile(t, gitstore.Remote{URL: cfg.Repos[0].URL}, cardOnePath); !strings.Contains(got, "progress: 55") {
		t.Fatalf("the write was lost to a replay cut short:\n%s", got)
	}
}

// Health answers from the store's state, never from who holds its lock: a
// request checking the store at the same moment is not a restore.
func TestHealthOfAWholeStoreIsOkWhileTheCheckIsBusy(t *testing.T) {
	gb, _ := openLostTestBackend(t, 0, io.Discard)
	gb.be.git.lostMu.Lock()
	defer gb.be.git.lostMu.Unlock()
	if err := gb.StoreLost(); err != nil {
		t.Fatalf("StoreLost() on a whole store with its check busy = %v, want nil", err)
	}
}

// Close stops the sync and maintenance and waits for them: a tick after it
// would find the directory gone and restore it, taking the lock again for a
// process that has handed it back.
func TestACloseStopsTheSyncBeforeItCanRestore(t *testing.T) {
	gb, cfg := openLostTestBackendCfg(t, 10*time.Millisecond, io.Discard)
	if err := gb.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(cfg.DataDir); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // twenty ticks to restore it in
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "repos")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a closed backend restored its clone: %v", err)
	}
	held, err := lockDataDir(cfg.DataDir)
	if err != nil {
		t.Fatalf("a closed backend took its lock back: %v", err)
	}
	_ = held.Close()
}

// A journal that cannot be rewritten after a push — the state directory
// turned unwritable — is said once in the log, not only at the next refused
// commit: the operator learns it while nothing is at stake yet.
func TestAJournalThatCannotBeRewrittenAfterAPushIsLogged(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not stop a write on Windows")
	}
	logs := &lockedBuffer{}
	gb, cfg := openLostTestBackendCfg(t, 0, logs)
	setOne(t, gb.be, gb.board, 55)
	jdir := journalDir(cfg.StateDir, cfg.DataDir)
	if err := os.Chmod(jdir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(jdir, 0o700) })

	for range 2 {
		if err := gb.be.syncNow(context.Background(), storeKey(gb.board)); err != nil {
			t.Fatal(err)
		}
	}
	if n := strings.Count(logs.String(), "the journal of unpushed writes cannot be written"); n != 1 {
		t.Fatalf("journal warnings = %d, want exactly one:\n%s", n, logs.String())
	}
}

// A store whose journal is not replayed yet — the replay had to deepen and
// the remote was out of reach — reads as being restored, and the next check
// replays it: then writes go through again.
func TestAJournalLeftPendingIsReplayedByTheNextCheck(t *testing.T) {
	gb, cfg := openLostTestBackendCfg(t, 0, io.Discard)
	setOne(t, gb.be, gb.board, 55)
	d := &gb.be.git.domains[0]
	dir := filepath.Join(cfg.DataDir, "repos", "board")
	again, _, err := cloneOrOpen(dir, d.remote, d.restore.opts, d.restore.url, gb.be.git.log)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Repo.Adopt(again); err != nil {
		t.Fatal(err)
	}
	if d.Repo.JournalTaken() {
		t.Fatal("an adopted store took a journal it has not replayed")
	}
	if err := gb.StoreLost(); !errors.Is(err, ErrStoreRestoring) {
		t.Fatalf("StoreLost() with the journal pending = %v, want ErrStoreRestoring", err)
	}

	if err := gb.be.refuseLost(); err != nil {
		t.Fatalf("the door did not replay the pending journal: %v", err)
	}
	if !d.Repo.JournalTaken() || gb.StoreLost() != nil {
		t.Fatal("the journal is still pending after the check")
	}
	setOne(t, gb.be, gb.board, 66)
	if got := progressOfOne(t, gb); got != 66 {
		t.Fatalf("progress = %d, want the write after the replay", got)
	}
}

// A rerun runs exactly the group that failed. Ops of the same action that
// did not make the first run — one still waiting out its coalescing delay —
// are not swept into it: the rerun skips a repository holding its group, and
// those ops would be skipped with it, unwritten.
func TestARerunTakesOnlyTheOpsOfItsFirstRun(t *testing.T) {
	be, _ := gitStore(t, gitRemoteSeeded(t))
	e := be.store.entry("acme")
	var ran []string
	op := func(name, group string, restores int) pendingOp {
		var since time.Time
		if restores > 0 {
			since = time.Now()
		}
		return pendingOp{desc: name, kind: name, action: actionRef{ID: "act-1", Name: "patch"}, group: group, restores: restores, rerunSince: since,
			apply: func(*board.Board) {}, exec: func(context.Context) error { ran = append(ran, name); return nil }}
	}
	e.mu.Lock()
	e.pending = []pendingOp{op("stage", "group-1", 1), op("progress", "", 0)}
	e.mu.Unlock()
	if _, err := be.execGroup(context.Background(), e, op("team", "group-1", 1)); err != nil {
		t.Fatal(err)
	}
	if strings.Join(ran, ",") != "team,stage" {
		t.Fatalf("the rerun ran %v, want only its first run's team,stage", ran)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.pending) != 1 || e.pending[0].kind != "progress" {
		t.Fatalf("pending after the rerun = %d ops, want the progress op left for its own group", len(e.pending))
	}
}

// An op put back for a rerun is not replaced by a newer write of the same
// key: the newer one would carry no group, and the rerun would run in its
// place as a new group, repeating what the first run committed.
func TestAnOpPutBackIsNotCoalescedAway(t *testing.T) {
	be, _ := gitStore(t, gitRemoteSeeded(t))
	e := be.store.entry("acme")
	put := pendingOp{key: "one/progress", itemID: "one", kind: "progress", group: "group-1", rerunSince: time.Now(), apply: func(*board.Board) {}}
	e.mu.Lock()
	e.pending = []pendingOp{put}
	e.draining = true // no worker: the test reads the queue
	e.mu.Unlock()
	e.mu.Lock()
	release := be.enqueueLocked(context.Background(), e, pendingOp{key: "one/progress", itemID: "one", kind: "progress", apply: func(*board.Board) {}})
	n, kept := len(e.pending), e.pending[0].group
	e.mu.Unlock()
	release()
	if n != 2 || kept != "group-1" {
		t.Fatalf("queue = %d ops, first group %q; want the put-back op kept and the new one behind it", n, kept)
	}
}

func gitRemoteSeeded(t *testing.T) gitstore.Remote {
	t.Helper()
	remote := gitRemote(t)
	seedGitRemote(t, remote)
	return remote
}

// Every op of a group is put back under the group's id, so the rerun takes
// all of them in one group again: two writes of one request whose commit
// met a lost directory land as one commit. Without the id on every op the
// leader would rerun alone and the rest would run as a new group, which a
// domain that already took the group's share would commit a second time.
func TestARerunPutsBackEveryOpOfItsGroup(t *testing.T) {
	gb, cfg := openLostTestBackendCfg(t, 0, io.Discard)
	be := gb.be
	bd, err := be.LoadBoard(progressCtx(), gb.board)
	if err != nil {
		t.Fatal(err)
	}
	const id = "01JB4KA0M2P4R6T8V0X2Z4B6R1"
	ctx := withAction(board.WithActor(context.Background(), "alice"), id, "patch")
	be.holdAction(id)
	one := cardByTitle(bd, "one")
	if err := be.SetZone(ctx, bd, one, board.ZoneKey("red")); err != nil {
		t.Fatal(err)
	}
	if err := be.SetProgress(ctx, bd, one, 55); err != nil {
		t.Fatal(err)
	}
	time.Sleep(coalesceWindow + 100*time.Millisecond) // both ready: one group
	// The lock alone: the ops read the clone and run, and only the commit
	// meets the loss, with every op of the group already taken.
	if err := os.Remove(filepath.Join(cfg.DataDir, "lock")); err != nil {
		t.Fatal(err)
	}
	be.releaseAction(id)
	waitQueue(t, be)

	if n, _ := be.git.primary().Unpushed(); n != 1 {
		t.Fatalf("unpushed after the rerun = %d, want the request's one commit", n)
	}
	if got := progressOfOne(t, gb); got != 55 {
		t.Fatalf("progress = %d, want 55", got)
	}
}

// A restore deepens a fresh shallow clone (gitstore.RerunWindow), so a
// group run again right after it finds its own commit even when another
// replica pushed on top of it before the clone was lost.
func TestARestoreDeepensTheFreshCloneForARerun(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	dir := filepath.Join(t.TempDir(), "remote.git")
	if out, err := exec.Command("git", "init", "--bare", "-q", "-b", "main", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	remote := gitstore.Remote{URL: dir}
	seedGitRemote(t, remote)
	cfg := &GitConfig{Repos: []RepoSpec{{Name: "board", URL: dir}}, DataDir: t.TempDir(), StateDir: t.TempDir(),
		Committer: gitstore.Identity{Name: "aeman", Email: "aeman@test"}}
	gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	gb.be.git.pushDelay = 0
	t.Cleanup(func() { _ = gb.Close() })
	repo := gb.be.git.primary()
	if _, err := repo.Commit(gitstore.Action{Name: "progress", Actor: "alice", Summary: "x", Group: "group-1"},
		[]gitstore.FileWrite{{Path: cardOnePath, Data: []byte("---\ntitle: one\nteam: portal\nzone: yellow\nprogress: 55\nrank: a\ncreated: 2026-08-26T09:14:03Z\n---\n")}}); err != nil {
		t.Fatal(err)
	}
	if err := gb.be.syncNow(context.Background(), storeKey(gb.board)); err != nil {
		t.Fatal(err)
	}
	other, err := gitstore.Clone(context.Background(), memory.NewStorage(), remote, gitstore.Options{Committer: gitstore.Identity{Name: "o", Email: "o@x"}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Commit(gitstore.Action{Name: "other", Actor: "bob", Summary: "x"},
		[]gitstore.FileWrite{{Path: "cards/c/3/C3.md", Data: []byte("---\ntitle: three\nteam: portal\nrank: c\ncreated: 2026-08-26T09:16:03Z\n---\n")}}); err != nil {
		t.Fatal(err)
	}
	if err := other.Push(context.Background(), remote); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(cfg.DataDir, "repos", "board")); err != nil {
		t.Fatal(err)
	}
	if err := gb.be.git.storeLost(); err != nil {
		t.Fatal(err)
	}

	found := false
	if err := repo.Walk(repo.Head(), func(c *object.Commit) (bool, error) {
		found = gitstore.ParseTrailers(c.Message).Group == "group-1"
		return !found, nil
	}); err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("the restored clone does not reach the group's commit: a rerun would take its share again")
	}
}

// A journal the store cannot replay yet refuses writes, never reads: the
// clone is whole and is read as it is. Each failed replay is said at ERROR,
// like a failed restore.
func TestAJournalThatCannotBeReplayedIsLoggedAndTheBoardStillReads(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes do not deny reads on Windows")
	}
	logs := &lockedBuffer{}
	gb, cfg := openLostTestBackendCfg(t, 0, logs)
	setOne(t, gb.be, gb.board, 55)
	d := &gb.be.git.domains[0]
	dir := filepath.Join(cfg.DataDir, "repos", "board")
	again, _, err := cloneOrOpen(dir, d.remote, d.restore.opts, d.restore.url, gb.be.git.log)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Repo.Adopt(again); err != nil {
		t.Fatal(err)
	}
	journal := d.restore.opts.Journal
	if err := os.Chmod(journal, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(journal, 0o600) })

	if err := gb.be.refuseLost(); err == nil {
		t.Fatal("a write was let through with the journal not replayed")
	}
	if !strings.Contains(logs.String(), "level=ERROR") {
		t.Fatalf("a failed replay was not logged as an error:\n%s", logs.String())
	}
	bd, err := gb.be.loadRestoring(context.Background(), gb.board)
	if err != nil {
		t.Fatalf("a cold read with the journal pending: %v, want the board", err)
	}
	if got := cardByTitle(bd, "one").Progress; got != 55 {
		t.Fatalf("progress read with the journal pending = %d, want 55", got)
	}

	if err := os.Chmod(journal, 0o600); err != nil {
		t.Fatal(err)
	}
	gb.be.git.lostMu.Lock()
	gb.be.git.retryAt = time.Time{}
	gb.be.git.lostMu.Unlock()
	if err := gb.be.refuseLost(); err != nil {
		t.Fatalf("the replay once the journal reads again: %v", err)
	}
}

// While a restore keeps failing, every attempt is already said at ERROR:
// maintenance adds no hourly warning per board on top.
func TestMaintenanceIsQuietWhileARestoreKeepsFailing(t *testing.T) {
	logs := &lockedBuffer{}
	gb, cfg := openLostTestBackendCfg(t, 0, logs)
	if _, err := gb.be.LoadBoard(context.Background(), gb.board); err != nil {
		t.Fatal(err)
	}
	url := cfg.Repos[0].URL
	remote := gitTestRemotes[url]
	delete(gitTestRemotes, url)
	t.Cleanup(func() { gitTestRemotes[url] = remote })
	if err := os.RemoveAll(cfg.DataDir); err != nil {
		t.Fatal(err)
	}
	if err := gb.be.git.storeLost(); err == nil {
		t.Fatal("restore with the remote away succeeded")
	}

	gb.be.maintainPass(context.Background())
	gb.be.maintainPass(context.Background())
	if strings.Contains(logs.String(), "msg=maintenance") {
		t.Fatalf("maintenance warned on top of a failing restore:\n%s", logs.String())
	}
}

// The whole directory is removed, and before this process looks again a
// short-lived one clones into it, writes and exits. The clones have a HEAD
// again, but not the store this process read: a restore after a lost lock
// opens and adopts every domain, or reads fail on packs that are gone.
func TestARestoreAfterAnotherProcessCameAndWentAdoptsEveryClone(t *testing.T) {
	gb, cfg := openLostTestBackendCfg(t, 0, io.Discard)
	setOne(t, gb.be, gb.board, 55)
	if err := gb.be.syncNow(context.Background(), storeKey(gb.board)); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(cfg.DataDir); err != nil {
		t.Fatal(err)
	}

	other, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	other.be.git.pushDelay = 0
	setOne(t, other.be, other.board, 60)
	if err := other.be.syncNow(context.Background(), storeKey(other.board)); err != nil {
		t.Fatal(err)
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}

	setOne(t, gb.be, gb.board, 66)
	if err := gb.be.syncNow(context.Background(), storeKey(gb.board)); err != nil {
		t.Fatalf("sync after the restore: %v", err)
	}
	if got := progressOfOne(t, gb); got != 66 {
		t.Fatalf("progress = %d, want the write made after the restore", got)
	}
}

// A restore after a lost lock that fails on one domain is tried again with
// the lock already held: every domain stays lost until it is opened and
// adopted again, or the retry keeps reading a clone another process made
// meanwhile.
func TestARetriedRestoreAfterALostLockAdoptsEveryClone(t *testing.T) {
	primary, closed := gitRemoteN(t, "board"), gitRemoteN(t, "closed")
	seedGitRemote(t, primary)
	seedClosedRemote(t, closed)
	cfg := &GitConfig{Repos: []RepoSpec{{Name: "board", URL: primary.URL}, {Name: "closed", URL: closed.URL}},
		DataDir: t.TempDir(), StateDir: t.TempDir()}
	gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	gb.be.git.pushDelay = 0
	t.Cleanup(func() { _ = gb.Close() })
	setProgressOf := func(be *storeBackend, boardID, title string, v int) {
		t.Helper()
		bd, err := be.LoadBoard(progressCtx(), boardID)
		if err != nil {
			t.Fatal(err)
		}
		if err := be.SetProgress(progressCtx(), bd, cardByTitle(bd, title), v); err != nil {
			t.Fatal(err)
		}
		waitQueue(t, be)
		if err := be.syncNow(context.Background(), storeKey(boardID)); err != nil {
			t.Fatal(err)
		}
	}
	setProgressOf(gb.be, gb.board, "three-closed", 30)
	if err := os.RemoveAll(cfg.DataDir); err != nil {
		t.Fatal(err)
	}
	other, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	other.be.git.pushDelay = 0
	setProgressOf(other.be, other.board, "three-closed", 40)
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}

	if err := os.RemoveAll(filepath.Join(cfg.DataDir, "repos", "board")); err != nil {
		t.Fatal(err)
	}
	saved := gitTestRemotes[primary.URL]
	delete(gitTestRemotes, primary.URL)
	t.Cleanup(func() { gitTestRemotes[primary.URL] = saved })
	if err := gb.be.git.storeLost(); err == nil {
		t.Fatal("the first restore succeeded with the primary remote away")
	}
	gitTestRemotes[primary.URL] = saved
	gb.be.git.lostMu.Lock()
	gb.be.git.retryAt = time.Time{}
	gb.be.git.lostMu.Unlock()
	if err := gb.be.git.storeLost(); err != nil {
		t.Fatalf("the retried restore: %v", err)
	}

	setProgressOf(gb.be, gb.board, "three-closed", 50)
	if got := remoteFile(t, closed, "cards/c/3/01JB4K2E7QZMX3R8V0N5T9WYC3.md"); !strings.Contains(got, "progress: 50") {
		t.Fatalf("the write after the retried restore did not reach the remote:\n%s", got)
	}
}
