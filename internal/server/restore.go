package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/aenix-io/aeman/pkg/gitstore"
)

// G90: the data directory is a cache. A clone removed under the running
// process — or the whole directory, lock file included — is restored in
// place: the lock is taken again at its path, each lost clone is cloned
// afresh into its own directory and adopted by the Repo every holder
// already has, its journal is replayed, and the boards are re-read with the
// queue's writes on top. Concurrent requests receive a retryable refusal.
//
// G91 is the one loss a process cannot repair: another live process took
// the directory after it was removed. That is latched until restart.
//
// A restore that fails — the remote unreachable, say — is retried with a
// growing pause rather than on every request, and never latched: the
// remote coming back is all it needs.

// domainRestore is what restoring one domain's clone needs.
type domainRestore struct {
	dir  string
	opts gitstore.Options
	url  string
}

const (
	restoreRetryMin = 5 * time.Second
	restoreRetryMax = 5 * time.Minute
)

// ErrStoreTaken and ErrStoreRestoring are storeLost as the health
// endpoints and the doors say it. They need no login, so neither names the
// data path; the log lines do. ErrStoreTaken is G91, the one a restart
// cures; ErrStoreRestoring is G90 under way, or failed and waiting to try
// again.
var (
	ErrStoreTaken     = errors.New("data directory taken by another process; restart required")
	ErrStoreRestoring = errors.New("data directory lost; restoring it, retry shortly")
)

// storeLost restores a data directory removed under the process and
// returns nil once it is whole again. It returns the latched G91 error when
// another process took the directory, and the restore's error, without
// trying again, until the pause after a failed restore has passed.
func (g *gitSync) storeLost() error {
	g.lostMu.Lock()
	defer g.lostMu.Unlock()
	if g.restoring.Load() {
		return ErrStoreRestoring
	}
	if err := g.latched(); err != nil {
		return err
	}
	args, err := g.findLost()
	if err == nil {
		return g.replayPending()
	}
	if g.restoreErr != nil && time.Now().Before(g.retryAt) {
		return g.restoreErr
	}
	g.restoring.Store(true)
	g.lostMu.Unlock()
	rerr := g.restore()
	g.lostMu.Lock()
	g.restoring.Store(false)
	if errors.Is(rerr, errCannotRestore) {
		return g.latch("the data directory was removed under this process and this store cannot clone it again; sync and writes stopped, restart required", errors.Join(err, rerr), args)
	}
	if errors.Is(rerr, errDataDirTaken) {
		return g.latch("another aeman process took the data directory after it was removed; sync and writes stopped, restart required", errors.Join(err, rerr), args)
	}
	g.restoreFailed.Store(rerr != nil)
	if rerr != nil {
		g.backoff = min(max(2*g.backoff, restoreRetryMin), restoreRetryMax)
		g.retryAt = time.Now().Add(g.backoff)
		g.restoreErr = fmt.Errorf("%w; restoring it failed: %w", err, rerr)
		g.log.Error("the data directory was removed under this process and restoring it failed; trying again later",
			append(args, "err", rerr, "retryIn", g.backoff)...)
		return g.restoreErr
	}
	g.restoreErr, g.backoff, g.retryAt = nil, 0, time.Time{}
	g.log.Warn("the data directory was removed under this process; restored it from the remote", append(args, "cause", err)...)
	// A replay that had to wait for the remote is not done yet.
	return g.replayPending()
}

// replayPending replays the journals a store has not taken in yet — a
// replay that had to deepen with the remote out of reach — retried with the
// restore's pause; the store refuses commits until then. Under lostMu.
func (g *gitSync) replayPending() error {
	var pending []int
	for i := range g.domains {
		if !g.domains[i].Repo.JournalTaken() {
			pending = append(pending, i)
		}
	}
	if len(pending) == 0 {
		g.restoreErr, g.backoff = nil, 0
		g.restoreFailed.Store(false)
		return nil
	}
	if g.restoreErr != nil && time.Now().Before(g.retryAt) {
		return g.restoreErr
	}
	g.restoring.Store(true)
	g.lostMu.Unlock()
	g.applyMu.Lock()
	var failed error
	for _, i := range pending {
		d := &g.domains[i]
		if err := replayJournal(d.Repo, d.remote, d.Name, g.log); err != nil {
			failed = err
			break
		}
		if !d.Repo.JournalTaken() {
			failed = fmt.Errorf("%w: %s", gitstore.ErrJournalPending, d.Name)
			break
		}
	}
	if failed == nil && g.onRestored != nil {
		g.onRestored()
	}
	g.applyMu.Unlock()
	g.lostMu.Lock()
	g.restoring.Store(false)
	if failed != nil {
		g.backoff = min(max(2*g.backoff, restoreRetryMin), restoreRetryMax)
		g.retryAt = time.Now().Add(g.backoff)
		g.restoreErr = failed
		g.restoreFailed.Store(true)
		g.log.Error("the journal of unpushed writes could not be replayed; writes are refused until it is, trying again later",
			"err", failed, "retryIn", g.backoff)
		return failed
	}
	g.restoreErr, g.backoff, g.retryAt = nil, 0, time.Time{}
	g.restoreFailed.Store(false)
	// The restore finishes here: a group the store refused while the
	// journal waited runs again (restoreGen) instead of being rolled back.
	g.restored.Add(1)
	g.log.Info("the journal of unpushed writes was replayed; writes are taken again")
	return nil
}

// findLost reports what is lost: the lock, or the first domain whose clone
// is gone, with the log arguments naming it. A domain found lost stays lost
// until a restore adopts a fresh clone for it: a clone that failed half way
// leaves a HEAD behind, and the HEAD check alone would then call the
// directory whole while the Repo still reads the removed one. Under lostMu,
// with no restore in progress.
func (g *gitSync) findLost() ([]any, error) {
	if err := g.lock.Lost(); err != nil {
		return nil, err
	}
	for i := range g.domains {
		d := &g.domains[i]
		if d.lostPending {
			return []any{"domain", d.Name}, fmt.Errorf("%w: %s", gitstore.ErrStoreLost, d.Name)
		}
		if err := d.Repo.CheckStore(); errors.Is(err, gitstore.ErrStoreLost) {
			if d.restore != nil {
				d.lostPending = true
			}
			return []any{"domain", d.Name}, err
		}
	}
	return nil, nil
}

// onlyJournalPending says the clones and the lock are whole and only a
// journal waits to be replayed: the store may be read, not written.
func (g *gitSync) onlyJournalPending() bool {
	g.lostMu.Lock()
	defer g.lostMu.Unlock()
	if g.restoring.Load() || g.latched() != nil {
		return false
	}
	_, err := g.findLost()
	return err == nil
}

// restoreGen counts the restores that succeeded: a write that failed while
// it moved was failed by the loss, and runs again.
func (g *gitSync) restoreGen() int64 { return g.restored.Load() }

// errCannotRestore is a lost domain with no directory to clone it into
// again (a store built over memory, in tests): only a restart helps.
var errCannotRestore = errors.New("this store cannot clone a lost repository again")

func (g *gitSync) latch(msg string, err error, args []any) error {
	lost := fmt.Errorf("%w; restart required", err)
	g.lost.Store(&lost)
	g.log.Error(msg, append(args, "err", err)...)
	return lost
}

// restore takes the lock again and clones every lost domain afresh. The
// apply lock keeps the queue's commits and the sync's rebases out while a
// Repo changes its store under them.
func (g *gitSync) restore() error {
	// A lost lock means the whole directory went: a clone found there now
	// was made by another process, not the store this one reads.
	lockLost := g.lock.Lost() != nil
	if err := g.lock.Reclaim(); err != nil {
		return err
	}
	g.remoteMu.Lock()
	defer g.remoteMu.Unlock()
	g.applyMu.Lock()
	defer g.applyMu.Unlock()
	if lockLost {
		// Marked now, not as each is reached: a retry runs with the lock
		// already held and would take a clone left behind for its own.
		for i := range g.domains {
			g.domains[i].lostPending = true
		}
	}
	for i := range g.domains {
		d := &g.domains[i]
		if !d.lostPending && !errors.Is(d.Repo.CheckStore(), gitstore.ErrStoreLost) {
			continue
		}
		r := d.restore
		if r == nil {
			return fmt.Errorf("%w: %s", errCannotRestore, d.Name)
		}
		// Marked before the clone: one that fails half way leaves a HEAD.
		d.lostPending = true
		if err := os.MkdirAll(r.dir, 0o750); err != nil {
			return fmt.Errorf("data dir: %w", err)
		}
		fresh, _, err := cloneOrOpen(r.dir, d.remote, r.opts, r.url, g.log)
		if err != nil {
			return err
		}
		if err := d.Repo.Adopt(fresh); err != nil {
			return err
		}
		// A group run again right after this restore looks for its commit
		// this far back; a shallow clone would end the look at depth 1.
		if shallow, _ := d.Repo.Storer().Shallow(); len(shallow) > 0 {
			dctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			if err := d.Repo.DeepenSince(dctx, d.remote, time.Now().Add(-gitstore.RerunWindow)); err != nil {
				g.log.Warn("could not deepen the clone after the restore; a group run again may repeat its share", "domain", d.Name, "err", err)
			}
			cancel()
		}
		if err := replayJournal(d.Repo, d.remote, d.Name, g.log); err != nil {
			return err
		}
		d.lostPending = false
	}
	g.restored.Add(1)
	if g.onRestored != nil {
		g.onRestored()
	}
	return nil
}

// storeLostPublic is the health endpoints' view, and never waits on a
// restore: G91 is ErrStoreTaken; a loss being restored, or whose restore
// failed, is ErrStoreRestoring. It reads the store's state, never who holds
// its lock — every request takes that lock to check, and a busy check is not
// a restore.
func (g *gitSync) storeLostPublic() error {
	if g.latched() != nil {
		return ErrStoreTaken
	}
	if g.restoring.Load() || g.restoreFailed.Load() {
		return ErrStoreRestoring
	}
	if g.lock.Lost() != nil {
		return ErrStoreRestoring
	}
	for i := range g.domains {
		r := g.domains[i].Repo
		if errors.Is(r.CheckStore(), gitstore.ErrStoreLost) || !r.JournalTaken() {
			return ErrStoreRestoring
		}
	}
	return nil
}

// refuseLost is the request doors' check: it restores a lost store before
// the write is applied, and refuses only what a restore could not repair —
// a write is never accepted and then rolled back by the drain.
func (b *storeBackend) refuseLost() error {
	if b == nil || b.git == nil {
		return nil
	}
	if b.git.storeLost() == nil {
		return nil
	}
	if b.git.latched() != nil {
		return ErrStoreTaken
	}
	return ErrStoreRestoring
}
