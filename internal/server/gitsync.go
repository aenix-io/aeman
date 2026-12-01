package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"

	"github.com/aenix-io/aeman/internal/forge"
	"github.com/aenix-io/aeman/pkg/board"
	"github.com/aenix-io/aeman/pkg/boardservice"
	"github.com/aenix-io/aeman/pkg/gitstore"
)

// The git backend behind the store. The cache and the coalescing queue stay
// exactly what they were — the user gets an answer in milliseconds — and
// behind them: the queue's executed writes become local commits, one per
// request (WithScope), a background push sends them, and a fetch on a timer
// brings other replicas' commits into the cache. A rejected push is
// re-applied on the remote's new tip and retried.

// coalesceWindow is how long a coalescable write (the progress slider) waits
// in the queue for the next value before it commits. A package variable so
// tests can shrink it.
var coalesceWindow = 500 * time.Millisecond

// gitOptions configures the sync.
type gitOptions struct {
	// PushDelay debounces the push after a drain; zero pushes at once.
	PushDelay time.Duration
	// SyncInterval is the fetch cadence; zero disables the ticker (tests
	// drive syncNow by hand).
	SyncInterval time.Duration
	// MaintainEvery is the maintenance cadence — repack, and the removal of
	// torn-move ghosts whose destination has landed; zero disables it.
	MaintainEvery time.Duration
	// HistoryMax caps on-demand deepening for a card's log; zero disables it.
	HistoryMax time.Duration
	// Links resolves GitHub issue/PR references in card descriptions to
	// their live title and state with the server credential; nil leaves
	// them as written.
	Links  *forgeLinks
	Logger *slog.Logger
	// Lock is the process's claim on the data directory, checked with the
	// clones for a directory removed under the process; nil checks only
	// the clones.
	Lock *dataLock
}

// gitDomain is one of the board's repositories and where it pushes.
type gitDomain struct {
	gitstore.Domain
	remote gitstore.Remote
	// restore is how its clone is made again (restore.go); nil for a store
	// that has no directory to make it in.
	restore *domainRestore
	// lostPending: lost, not restored yet — found so by findLost, or every
	// domain once the lock was lost (restore). Under lostMu or the active restore.
	lostPending bool
}

// gitSync is the per-store sync state.
type gitSync struct {
	domains    []gitDomain // primary first
	mb         *gitstore.MultiBackend
	pushDelay  time.Duration
	historyMax time.Duration
	links      *forgeLinks
	log        *slog.Logger

	// applyMu serializes the queue's commits with the sync's resets and
	// replays: a group in flight finishes its commit before a rebase moves
	// the branch, so the replay carries it instead of a stale flush
	// clobbering the other replica's fields.
	applyMu sync.Mutex

	// remoteMu keeps syncNow's network operations and their adoption out of
	// a clone's replacement. Ordinary commits do not wait for the network.
	remoteMu sync.Mutex

	// asOf keeps the boards of past days (and paces the deepen behind them);
	// see asofcache.go.
	asOf *asOfCache

	// lostMu guards loss detection and retry state, never network work.
	lock   *dataLock
	lostMu sync.Mutex
	// lost is what storeLost latched; atomic because every repository's
	// guard reads it, and storeLost holds lostMu while CheckStore runs the
	// guard.
	lost atomic.Pointer[error]
	// restoreErr is the last failed restore, retried after retryAt with a
	// pause that grows to restoreRetryMax; all three under lostMu.
	restoreErr error
	retryAt    time.Time
	backoff    time.Duration
	// restoring and restoreFailed are the same state for the health
	// endpoints, which do not take lostMu.
	restoring, restoreFailed atomic.Bool
	// onRestored re-reads the boards after a restore.
	onRestored func()
	// restored counts the restores that succeeded (restoreGen).
	restored atomic.Int64
	// stop ends the sync and maintenance loops and waits for them; Close
	// calls it.
	stop func()

	mu            sync.Mutex
	journalWarned bool
	lastPushErr   error
	pushTimer     *time.Timer
	pushing       bool
}

// latched is what storeLost found, or nil until it finds something.
func (g *gitSync) latched() error {
	if p := g.lost.Load(); p != nil {
		return *p
	}
	return nil
}

// guard is every repository's store guard. The latch comes first: the sync
// stops for every domain when one is lost, so a write to a surviving one
// would sit unpushed until a restart. The lock is checked on each call,
// since the write paths that bypass the queue never reach storeLost.
func (g *gitSync) guard() error {
	if err := g.latched(); err != nil {
		return err
	}
	return g.lock.Lost()
}

// primary is the repository that names the board.
func (g *gitSync) primary() *gitstore.Repo { return g.domains[0].Repo }

// newGitBackend builds the store's backend over the board's clones.
func newGitBackend(store *boardStore, domains []gitDomain, opts gitOptions) *storeBackend {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	ds := make([]gitstore.Domain, len(domains))
	for i, d := range domains {
		ds[i] = d.Domain
	}
	mb := gitstore.NewMultiBackend(ds, gitstore.BackendOptions{})
	g := &gitSync{domains: domains, mb: mb, pushDelay: opts.PushDelay, historyMax: opts.HistoryMax, links: opts.Links, log: opts.Logger,
		lock: opts.Lock, asOf: newAsOfCache()}
	// Commit, fetch and deepen consult CheckStore whichever path calls them,
	// the writes that bypass the queue included; the push and the repack do
	// not, and syncNow and maintainNow check before them.
	for _, d := range domains {
		d.Repo.SetStoreGuard(g.guard)
	}
	be := &storeBackend{inner: mb, store: store, git: g}
	g.onRestored = func() {
		for _, k := range be.store.keys() {
			if err := be.reloadFromTip(context.Background(), be.store.entry(k)); err != nil {
				g.log.Warn("re-read the board after a restore", "board", k, "err", err)
			}
		}
	}
	loops, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	g.stop = func() {
		cancel()
		running.Wait()
	}
	if opts.SyncInterval > 0 {
		running.Go(func() { be.runSync(loops, opts.SyncInterval) })
	}
	if opts.MaintainEvery > 0 {
		running.Go(func() { be.runMaintain(loops, opts.MaintainEvery) })
	}
	return be
}

// ---- the request's action -----------------------------------------------------------

type actionCtxKey struct{}

// actionRef is what a request is, for the commit it becomes.
// heldAction is a request still making its writes: the boards it queued into,
// so releasing it starts their workers (holdAction).
type heldAction struct {
	entries map[*boardEntry]context.Context
}

type actionRef struct {
	ID   string
	Name string
}

// withAction stamps the request's action on the context: every write made
// with it belongs to one commit.
func withAction(ctx context.Context, id, name string) context.Context {
	ctx = boardservice.WithActionID(ctx, id)
	return context.WithValue(ctx, actionCtxKey{}, actionRef{ID: id, Name: name})
}

func actionFrom(ctx context.Context) actionRef {
	a, _ := ctx.Value(actionCtxKey{}).(actionRef)
	return a
}

// scopeFor opens the git scope for a group of ops sharing an action.
func (g *gitSync) scopeFor(ctx context.Context, op pendingOp) (context.Context, func() (plumbing.Hash, error), gitstore.Action) {
	name := op.action.Name
	if name == "" {
		name = op.kind
	}
	if name == "" {
		name = "write"
	}
	act := gitstore.Action{Name: name, ID: op.action.ID, Actor: op.actor, At: time.Now(), Summary: op.desc, Group: op.group, RerunSince: op.rerunSince}
	if act.Summary == "" {
		act.Summary = name
	}
	sctx, flush := gitstore.WithScope(ctx, act)
	return sctx, flush, act
}

// sameAction reports whether two ops belong to the same request.
func sameAction(a, b pendingOp) bool {
	return a.action.ID != "" && a.action.ID == b.action.ID
}

// execGroup runs the popped op and every queued op of the same request
// under one git scope, so they land as one commit. On success the group is
// recorded for the push; the in-flight marker covers the whole group. An op
// runs once: a write into the staged tree has no transient failure mode
// worth a retry, and a create retried after an ambiguous failure would
// duplicate the card. It returns every op it took off the queue, the first
// included, so a failure can undo the optimistic guards of all of them.
func (b *storeBackend) execGroup(ctx context.Context, e *boardEntry, first pendingOp) ([]pendingOp, error) {
	taken := []pendingOp{first}
	if b.git == nil {
		// No repository behind the store (the queue's own tests run over a
		// fake backend): the op runs, nothing commits.
		return taken, first.exec(ctx)
	}
	b.git.applyMu.Lock()
	defer b.git.applyMu.Unlock()
	named := first
	if s := b.takeActionName(first.action.ID); s != "" {
		named.desc = s
	}
	sctx, flush, _ := b.git.scopeFor(ctx, named)
	if err := first.exec(sctx); err != nil {
		return taken, err
	}
	for {
		e.mu.Lock()
		// A rerun takes exactly its first run's ops (retryAfterRestore
		// marked them with its group), never ops that missed that run.
		if len(e.pending) == 0 || !sameAction(first, e.pending[0]) || time.Now().Before(e.pending[0].notBefore) ||
			(!first.rerunSince.IsZero() && e.pending[0].group != first.group) {
			e.mu.Unlock()
			break
		}
		next := e.pending[0]
		e.pending = e.pending[1:]
		e.mu.Unlock()
		taken = append(taken, next)
		if err := next.exec(sctx); err != nil {
			return taken, err
		}
	}
	hash, err := flush()
	if err != nil {
		return taken, err
	}
	if !hash.IsZero() {
		b.refreshCards(sctx, e, gitstore.ScopeCards(sctx))
		b.committed(e)
	}
	return taken, nil
}

// refreshCards brings the cards a commit named up to date from the tree —
// what the optimistic apply could not know: a moved card's new domain, the
// cascade that followed it, doneFrom on reaching 100 — and tells the
// watchers about the ones that actually differ. Refresh, never resurrect: a
// card no longer in the cache was deleted by this very request.
func (b *storeBackend) refreshCards(ctx context.Context, e *boardEntry, ids []string) {
	if len(ids) == 0 {
		return
	}
	fresh, err := b.inner.LoadCards(ctx, board.Board{}, ids)
	if err != nil {
		b.git.log.Warn("refresh after commit failed", "err", err)
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var changed []string
	for _, c := range fresh {
		for i := range e.board.Cards {
			if e.board.Cards[i].ItemID != c.ItemID {
				continue
			}
			if !reflect.DeepEqual(e.board.Cards[i], c) {
				e.board.Cards[i] = c
				changed = append(changed, c.ItemID)
			}
			break
		}
	}
	if len(changed) == 0 {
		return
	}
	// Later queued writes to these cards predate nothing on the tree yet;
	// replay them so the cache keeps saying what the user asked.
	if e.inflight != nil {
		e.inflight.apply(&e.board)
	}
	for _, op := range e.pending {
		op.apply(&e.board)
	}
	for _, id := range changed {
		for i := range e.board.Cards {
			if e.board.Cards[i].ItemID == id {
				e.cardChanged("", e.board.Cards[i], "MODIFIED")
				break
			}
		}
	}
}

// ---- push ------------------------------------------------------------------------------

// committed schedules a push after a group committed.
func (b *storeBackend) committed(e *boardEntry) {
	g := b.git
	g.mu.Lock()
	if (g.pushDelay > 0 || g.pushTimer != nil) && g.pushTimer == nil {
		e.mu.Lock()
		key := storeKey(e.board.Board)
		e.mu.Unlock()
		g.pushTimer = time.AfterFunc(g.pushDelay, func() {
			_ = b.syncNow(context.Background(), key)
		})
	}
	g.mu.Unlock()
}

// unpushedAge is how long the oldest unpushed commit, in any domain, has
// been waiting; zero when everything is on the remotes. The commits are
// read from the clones, so what an earlier run left behind counts too.
func (b *storeBackend) unpushedAge(_ string) time.Duration {
	var oldest time.Time
	for _, d := range b.git.domains {
		cs, err := d.Repo.UnpushedCommits()
		if err != nil || len(cs) == 0 {
			continue
		}
		if w := cs[0].Committer.When; oldest.IsZero() || w.Before(oldest) {
			oldest = w
		}
	}
	if oldest.IsZero() {
		return 0
	}
	return time.Since(oldest)
}

// syncNow runs one sync cycle for the board: push every domain with
// unpushed commits; on a rejection re-apply that domain on the new tip and
// push again; then fetch and adopt what others pushed.
// syncNowWaiting is syncNow for the SHUTDOWN path: where syncNow steps
// aside when another push is already running — right, while the process
// lives, since that push is doing the work — a stop cannot. Stepping aside
// there reports a flush that never happened, and the process exits believing
// it pushed. So this waits for the running push to finish and then pushes
// what is left, or gives up with the context and says so.
func (b *storeBackend) syncNowWaiting(ctx context.Context, key string) error {
	for {
		b.git.mu.Lock()
		busy := b.git.pushing
		b.git.mu.Unlock()
		if !busy {
			return b.syncNow(ctx, key)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("a push was still running when the drain gave up: %w", ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (b *storeBackend) syncNow(ctx context.Context, key string) error {
	g := b.git
	// Before the push: a push reads the clone without CheckStore.
	if err := g.storeLost(); err != nil {
		return err
	}
	g.mu.Lock()
	if g.pushing {
		g.mu.Unlock()
		return nil
	}
	g.pushing = true
	if g.pushTimer != nil {
		g.pushTimer.Stop()
		g.pushTimer = nil
	}
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.pushing = false
		g.mu.Unlock()
	}()

	g.remoteMu.Lock()
	defer g.remoteMu.Unlock()
	e := b.store.entry(key)
	for attempt := 0; ; attempt++ {
		rejected, tip, err := g.pushAll(ctx)
		if err != nil {
			return err
		}
		if rejected == nil {
			break
		}
		if attempt >= 5 {
			return fmt.Errorf("push kept losing races on %s", rejected.Name)
		}
		if err := b.rebaseDomain(ctx, e, rejected, tip); err != nil {
			return err
		}
		// Backoff with jitter so two replicas do not lock-step.
		time.Sleep(time.Duration(rand.IntN(50)+10*attempt) * time.Millisecond) //nolint:gosec // jitter, not security
	}
	err := b.adoptRemote(ctx, e)
	g.reportJournal()
	return err
}

// reportJournal says, once per streak, that a domain's journal could not be
// rewritten after a push, rebase or reset: the journal is still correct —
// a replay drops what landed — but the next commit will be refused, and the
// state directory is the operator's to fix.
func (g *gitSync) reportJournal() {
	var failed error
	for i := range g.domains {
		if err := g.domains[i].Repo.JournalErr(); err != nil {
			failed = err
			break
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case failed != nil && !g.journalWarned:
		g.journalWarned = true
		g.log.Warn("the journal of unpushed writes cannot be written; new writes will be refused until it can", "err", failed)
	case failed == nil && g.journalWarned:
		g.journalWarned = false
		g.log.Info("the journal of unpushed writes is written again")
	}
}

// pushAll pushes every domain with unpushed commits. It returns the first
// domain whose push was rejected because its remote moved, with the tip
// fetched; a push that fails with nothing new on the remote, or an
// unreachable remote, is an error (G10) and the commits stay.
func (g *gitSync) pushAll(ctx context.Context) (*gitDomain, plumbing.Hash, error) {
	for i := range g.domains {
		d := &g.domains[i]
		n, err := d.Repo.Unpushed()
		if err != nil {
			return nil, plumbing.ZeroHash, err
		}
		if n == 0 {
			continue
		}
		// Push through the system git: go-git's own push cannot finish its
		// object walk inside any deadline on a real board's graph. Only for an
		// on-disk store over an HTTP(S) remote — production's shape, and what
		// the system git can actually speak; an in-memory store or a test's
		// custom transport falls back to the go-git push, which is fine at
		// their size.
		if !pushesThroughGit(d.remote.URL) || d.Repo.Dir() == "" {
			err = d.Repo.Push(ctx, d.remote)
		} else if user, pass, cerr := gitCred(ctx, d.remote.Auth); cerr != nil {
			err = cerr
		} else {
			err = d.Repo.PushGit(ctx, d.remote.URL, user, pass)
		}
		if err == nil {
			continue
		}
		// Rejected or unreachable: the fetch decides which.
		tip, moved, ferr := d.Repo.Fetch(ctx, d.remote)
		if ferr != nil || !moved {
			g.mu.Lock()
			g.lastPushErr = err
			g.mu.Unlock()
			if ferr != nil {
				return nil, plumbing.ZeroHash, fmt.Errorf("push %s failed and the remote is unreachable: %w", d.Name, err)
			}
			return nil, plumbing.ZeroHash, fmt.Errorf("push %s failed with nothing new on the remote: %w", d.Name, err)
		}
		return d, tip, nil
	}
	g.mu.Lock()
	g.lastPushErr = nil
	g.mu.Unlock()
	return nil, plumbing.ZeroHash, nil
}

// pushesThroughGit reports whether a remote should be pushed with the system
// git rather than go-git: an HTTP(S) URL, which is production's transport and
// one the git binary can speak. A custom test transport or another scheme
// keeps the go-git push.
func pushesThroughGit(url string) bool {
	return strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://")
}

// gitCred resolves the git username and password for a domain's remote so the
// system git can push it. A static token is a BasicAuth; a GitHub App mints a
// fresh installation token per call. A nil auth (a public or on-disk remote)
// has no credential.
func gitCred(ctx context.Context, auth transport.AuthMethod) (string, string, error) {
	switch a := auth.(type) {
	case nil:
		return "", "", nil
	case *githttp.BasicAuth:
		return a.Username, a.Password, nil
	case *forge.AppGitAuth:
		return a.Credential(ctx)
	default:
		return "", "", fmt.Errorf("no git credential for %T", auth)
	}
}

// rebaseDomain re-applies one domain's unpushed commits on its remote's new
// tip and refreshes the cache from the result.
func (b *storeBackend) rebaseDomain(ctx context.Context, e *boardEntry, d *gitDomain, tip plumbing.Hash) error {
	g := b.git
	g.applyMu.Lock()
	defer g.applyMu.Unlock()
	res, err := d.Repo.Rebase(tip)
	if err != nil {
		return err
	}
	g.log.Info("re-applied on the remote's tip", "domain", d.Name, "replayed", res.Replayed, "dropped", res.Dropped)
	return b.reloadFromTip(ctx, e)
}

// adoptRemote fetches every domain and, when a remote moved and nothing
// local is pending, moves onto its tip — a plain reset, or a replay when the
// domain still holds unpushed commits — and reloads the cache once; the
// diff becomes watch events for everyone.
func (b *storeBackend) adoptRemote(ctx context.Context, e *boardEntry) error {
	g := b.git
	g.applyMu.Lock()
	defer g.applyMu.Unlock()
	moved := false
	for i := range g.domains {
		d := &g.domains[i]
		tip, m, err := d.Repo.Fetch(ctx, d.remote)
		if err != nil {
			return err
		}
		if !m {
			continue
		}
		e.mu.Lock()
		busy := len(e.pending) > 0 || e.inflight != nil
		e.mu.Unlock()
		if busy {
			return nil // the drain will bring its own push; the rebase there adopts the tip
		}
		if n, _ := d.Repo.Unpushed(); n > 0 {
			if _, err := d.Repo.Rebase(tip); err != nil {
				return err
			}
		} else if err := d.Repo.ResetTo(tip); err != nil {
			return err
		}
		moved = true
	}
	if !moved {
		// Every domain answered and none had anything new: the cache IS the
		// remote. Saying so is what keeps a board nobody has opened for an
		// hour from being re-read from scratch when someone finally does —
		// the staleness clock was written for a store that could not ask.
		e.verify()
		return nil
	}
	if err := b.reloadFromTip(ctx, e); err != nil {
		return err
	}
	b.normalizeAfterFetch(ctx, e)
	return nil
}

// normalizeAfterFetch places the tasks another writer left with no valid key
// (Q11), as one action of its own: the fetch is what brings them in. The
// plan is deterministic over the board, so two replicas that both fetched
// the same file write the same key.
func (b *storeBackend) normalizeAfterFetch(ctx context.Context, e *boardEntry) {
	e.mu.Lock()
	boardID := e.board.Board
	e.mu.Unlock()
	actx := withAction(context.WithoutCancel(ctx), gitstore.NewID(time.Now()), "place")
	if n, err := b.sweeper().Normalize(actx, boardID); err != nil {
		b.git.log.Warn("normalise the order after a fetch", "err", err)
	} else if n > 0 {
		b.git.log.Info("tasks with no key placed", "count", n)
	}
}

// reloadFromTip re-reads the board from the local branch and installs it.
// The recent-card guards exist for a store that answers stale reads; the
// branch tip is never stale — it holds every write we made — so they are
// dropped first, or a card we just re-applied would keep its pre-rebase
// shape in the cache.
func (b *storeBackend) reloadFromTip(ctx context.Context, e *boardEntry) error {
	e.mu.Lock()
	boardID := e.board.Board
	e.mu.Unlock()
	fresh, err := b.inner.LoadBoard(ctx, boardID)
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.recentCards = map[string]time.Time{}
	e.recentGone = map[string]time.Time{}
	e.recentMove = time.Time{}
	e.mu.Unlock()
	b.install(e, fresh)
	return nil
}

// runSync is the fetch ticker: every interval, one tick per known board,
// until ctx ends.
func (b *storeBackend) runSync(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		return
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			// Checked before the boards: a daemon nobody has asked yet has
			// no board to tick, and its directory can be lost all the same.
			if b.git.storeLost() != nil {
				continue
			}
			for _, k := range b.store.keys() {
				// Every tick is BOUNDED. It holds the apply lock across a
				// network fetch, and the queue's commits need that lock, so
				// a fetch that never returns — a laptop that slept, a
				// half-open socket to the forge — stops the queue for as
				// long as it hangs. Unbounded, that was forever: writes
				// piled up uncommitted, and a shutdown then dropped them.
				//
				// The bound is shorter than the shutdown's drain window
				// (see Server.Run) on purpose: a stall must let go of the
				// lock in time for the drain to still empty the queue.
				// Losing a tick costs nothing — the next one repeats it.
				tickCtx, cancel := context.WithTimeout(ctx, syncTickTimeout)
				err := b.tick(tickCtx, k)
				cancel()
				if err != nil && !errors.Is(err, context.Canceled) {
					b.git.log.Warn("sync", "board", k, "err", err)
				}
			}
		}
	}
}

// syncTickTimeout bounds one fetch tick. It is deliberately shorter than the
// 20s the shutdown gives the queue to drain: the tick holds the apply lock
// that the queue's commits need, so it has to let go while there is still
// time to empty the queue. An incremental fetch takes well under this; a tick
// that does not finish is skipped and repeated on the next interval.
const syncTickTimeout = 15 * time.Second

// startupMaintainDelay is how long after boot the first maintenance pass runs.
// A pass packs the store (go-git never does), and it runs at startup and not
// only every MaintainEvery because a busy process restarts (deploy, OOM) more
// often than that interval, so a plain ticker's first tick often never
// arrives; the delay lets the initial board load settle before the repack
// takes the apply lock. A var so tests can shorten it.
var startupMaintainDelay = 30 * time.Second

// tick is one fetch-tick cycle for a board: sync, then the housekeeping the
// server does as itself — resolving the titles a create-by-URL never got.
// (The sweep that filed process turns here is gone with the feature.)
func (b *storeBackend) tick(ctx context.Context, key string) error {
	if err := b.syncNow(ctx, key); err != nil {
		return err
	}
	b.sweepTitles(ctx, key)
	return nil
}

// sweepTitles finishes the create-by-URL cards whose background resolve never
// landed — the process was restarted, the forge was slow, the storer could not
// write — by asking the forge again and renaming what it can. It is
// housekeeping: it never fails a tick, and what it cannot resolve is left as
// the readable fallback and said out loud, which is the part that was missing
// (the create's own resolve fails in silence, so five cards wore "Issue:
// owner/repo#N" for a week with nothing anywhere to say why).
func (b *storeBackend) sweepTitles(ctx context.Context, key string) {
	e := b.store.entry(key)
	e.mu.Lock()
	boardID, loaded := e.board.Board, e.loaded
	e.mu.Unlock()
	if !loaded {
		return // nobody has asked for this board yet
	}
	sctx := withAction(ctx, gitstore.NewID(time.Now()), "titles")
	done, waiting, err := b.sweeper().ResolveOpenTitles(sctx, boardID)
	if err != nil && !errors.Is(err, context.Canceled) {
		b.git.log.Warn("resolve titles", "board", key, "err", err)
	}
	if done > 0 || waiting > 0 {
		b.git.log.Info("card titles resolved", "board", key, "renamed", done, "waiting", waiting)
	}
}

// deepenSince decides whether a card's log, cut at truncated, is worth
// fetching more history for: back to the card's creation, never further
// than maxBack before now, and not when the clone already reaches that far.
func deepenSince(truncated, created time.Time, maxBack time.Duration, now time.Time) (time.Time, bool) {
	if truncated.IsZero() || maxBack <= 0 || created.IsZero() || !created.Before(truncated) {
		return time.Time{}, false
	}
	since := created
	if floor := now.Add(-maxBack); since.Before(floor) {
		since = floor
	}
	if !since.Before(truncated) {
		return time.Time{}, false
	}
	return since, true
}

// runMaintain is the maintenance ticker: every interval, one pass per known
// board.
func (b *storeBackend) runMaintain(ctx context.Context, every time.Duration) {
	pass := func() { b.maintainPass(ctx) }
	// A pass once the initial load has settled, then on every interval. Packing
	// only at the interval let the store bloat without bound whenever the
	// process turned over faster than it (see startupMaintainDelay): go-git
	// leaves an object loose per commit and a pack per fetch, and once enough
	// pile up a push cannot be built inside its deadline and the board stops
	// syncing.
	select {
	case <-ctx.Done():
		return
	case <-time.After(startupMaintainDelay):
	}
	pass()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pass()
		}
	}
}

// maintainPass runs maintenance over every board the store holds.
func (b *storeBackend) maintainPass(ctx context.Context) {
	// A directory another process took is never ours again, and the latch
	// was said once, at ERROR; a restore that keeps failing says each try
	// at ERROR. An hourly warning would only repeat either.
	if b.git.latched() != nil || b.git.restoreFailed.Load() {
		return
	}
	for _, k := range b.store.keys() {
		if _, err := b.maintainNow(ctx, k); err != nil && !errors.Is(err, context.Canceled) {
			b.git.log.Warn("maintenance", "board", k, "err", err)
		}
	}
}

// maintainNow is one maintenance pass: the stale copies of torn moves whose
// destination has landed are removed (G22) — one commit per domain, pushed
// at once — and the clones are repacked. It returns how many ghosts went.
func (b *storeBackend) maintainNow(ctx context.Context, key string) (int, error) {
	g := b.git
	// The repack does not commit, so CheckStore never sees it.
	if err := g.storeLost(); err != nil {
		return 0, err
	}
	g.applyMu.Lock()
	landed := func(domain string) bool {
		for _, d := range g.domains {
			if d.Name == domain {
				n, err := d.Repo.Unpushed()
				return err == nil && n == 0
			}
		}
		return false
	}
	swept, err := g.mb.SweepGhosts(ctx, landed)
	if err == nil {
		for _, d := range g.domains {
			if merr := d.Repo.Maintain(ctx); merr != nil {
				g.log.Warn("repack failed", "domain", d.Name, "err", merr)
			}
		}
	}
	g.applyMu.Unlock()
	if err != nil {
		return 0, err
	}
	if swept == 0 {
		return 0, nil
	}
	g.log.Info("maintenance removed torn-move ghosts", "count", swept)
	if err := b.reloadFromTip(ctx, b.store.entry(key)); err != nil {
		return swept, err
	}
	return swept, b.syncNow(ctx, key)
}

// CardLog is the card's feed from the commits (boardservice.LogReader); the
// queue may hold writes not yet committed, but the cache already shows them
// and the feed is what has happened, not what is about to.
// CardLogSince is the day feed's read: the card's events at or after the
// boundary. It never deepens — a day the horizon does not cover has no
// events to show anyway, and the feed must not pay a fetch per card.
func (b *storeBackend) CardLogSince(ctx context.Context, bd board.Board, id string, since time.Time) ([]board.Event, time.Time, error) {
	if b.git == nil {
		return nil, time.Time{}, nil
	}
	return b.git.mb.CardLogSince(ctx, bd, id, since)
}

// LoadBoardAsOf is the board of a past day (boardservice.AsOfReader). The
// repositories ARE the history, so the answer is the tree they had when that
// day ended — no cache to consult, no events to replay. A day behind the
// clone's horizon deepens once, the way a card's log does, and is answered
// if that brings it in; --history-max still bounds how far back that goes.
func (b *storeBackend) LoadBoardAsOf(ctx context.Context, boardID string, at time.Time) (board.Board, bool, error) {
	return b.loadPast(ctx, "at", at, func(ctx context.Context) (board.Board, bool, error) {
		return b.git.mb.LoadBoardAsOf(ctx, boardID, at)
	})
}

// LoadBoardOfDay is the board of a whole day (boardservice.DayReader): the
// same walk, cache and deepening over a reader that also gives back what the
// day removed. `to` names the answer, `from` is the day's start.
func (b *storeBackend) LoadBoardOfDay(ctx context.Context, boardID string, from, to time.Time) (board.Board, bool, error) {
	return b.loadPast(ctx, "day", to, func(ctx context.Context) (board.Board, bool, error) {
		return b.git.mb.LoadBoardOfDay(ctx, boardID, from, to)
	})
}

// loadPast is the past-day read itself: the cache, the deepen-once pacing and
// the second try. `kind` separates two readings of the same moment — the tree
// that moment ended with, and the day around it, which also holds what it
// removed — so one never answers for the other.
func (b *storeBackend) loadPast(ctx context.Context, kind string, at time.Time,
	load func(context.Context) (board.Board, bool, error)) (board.Board, bool, error) {
	if b.git == nil {
		return board.Board{}, false, boardservice.ErrNoHistory
	}
	// A date flip reads the same day three times (cards, sprints, roster),
	// and each read is a commit walk plus a full parse of every tree. The
	// answer is kept until a commit lands — and the three arrive together,
	// so the first read is the one the other two wait on rather than repeat.
	key := kind + "\x00" + b.git.asOfKey(at)
	if bd, kept := b.git.asOf.get(key); kept {
		return bd, true, nil
	}
	fl, mine := b.git.asOf.begin(key)
	if !mine {
		select {
		case <-fl.done:
			// The flight keeps its own snapshot and may have many followers;
			// each caller receives an independently writable result.
			return detached(fl.bd), fl.ok, fl.err
		case <-ctx.Done():
			return board.Board{}, false, ctx.Err()
		}
	}
	bd, ok, err := b.readPast(ctx, key, at, load)
	b.git.asOf.finish(key, fl, bd, ok, err)
	return bd, ok, err
}

// readPast is loadPast's own work, once the flight is ours: the cache, the
// deepen-once pacing and the second try.
func (b *storeBackend) readPast(ctx context.Context, key string, at time.Time,
	load func(context.Context) (board.Board, bool, error)) (board.Board, bool, error) {
	bd, ok, err := load(ctx)
	if err != nil {
		return bd, ok, err
	}
	if ok {
		b.git.asOf.put(key, bd)
		b.git.asOf.reached(at.Format(time.RFC3339))
		return bd, true, nil
	}
	if b.git.historyMax <= 0 || at.Before(time.Now().Add(-b.git.historyMax)) {
		return board.Board{}, false, nil
	}
	// Once per day, then not again for a while: the three reads of one flip
	// arrive together, and a day the remote itself does not hold would
	// otherwise pull history on every request for as long as that date stays
	// on screen.
	if !b.git.asOf.shouldDeepen(at.Format(time.RFC3339), time.Now()) {
		return board.Board{}, false, nil
	}
	// A day before the boundary needs the commit that PRECEDES it, so the
	// deepen reaches a little further back than the day itself. One domain
	// refusing to deepen does not decide the answer — a repository that
	// already holds everything reports one (go-git calls an empty
	// upload-pack an error), and the load below is what actually knows
	// whether the day is reachable now.
	since := at.Add(-24 * time.Hour)
	for _, d := range b.git.domains {
		if err := d.Repo.DeepenSince(ctx, d.remote, since); err != nil {
			b.git.log.Warn("history deepen for a past day failed", "domain", d.Name, "err", err)
		}
	}
	bd, ok, err = load(ctx)
	if ok && err == nil {
		b.git.asOf.put(key, bd)
		b.git.asOf.reached(at.Format(time.RFC3339))
	}
	return bd, ok, err
}

// asOfKey names one reading of a past day: the moment, and what every
// domain's branch pointed at while it was read. A commit landing — ours or
// another replica's — makes a new key, so a kept board is never stale.
func (g *gitSync) asOfKey(at time.Time) string {
	key := at.UTC().Format(time.RFC3339Nano)
	for _, d := range g.domains {
		key += "\x00" + d.Name + ":" + d.Repo.Head().String()
		// The HORIZON is part of the answer too: a deepen moves the shallow
		// boundary and makes days readable that were not, without the branch
		// moving at all.
		if shallow, err := d.Repo.Storer().Shallow(); err == nil {
			for _, h := range shallow {
				key += "+" + h.String()
			}
		}
	}
	return key
}

func (b *storeBackend) CardLog(ctx context.Context, bd board.Board, id string) ([]board.Event, time.Time, error) {
	if b.git == nil {
		return nil, time.Time{}, nil
	}
	events, truncated, err := b.git.mb.CardLog(ctx, bd, id)
	if err != nil {
		return nil, time.Time{}, err
	}
	// A log cut by the horizon deepens on demand, back to the card's
	// creation and no further than --history-max, then reads again.
	var created time.Time
	for _, c := range bd.Cards {
		if c.ItemID == id {
			created, _ = time.Parse(time.RFC3339, c.CreatedAt)
		}
	}
	since, ok := deepenSince(truncated, created, b.git.historyMax, time.Now())
	if !ok {
		return events, truncated, nil
	}
	for _, d := range b.git.domains {
		if err := d.Repo.DeepenSince(ctx, d.remote, since); err != nil {
			b.git.log.Warn("history deepen for a log failed", "domain", d.Name, "err", err)
			return events, truncated, nil
		}
	}
	return b.git.mb.CardLog(ctx, bd, id)
}

// createMinted is the git path of CreateCard: the store mints the final id
// — the same way the backend would, so an iteration's id is the
// deterministic one — installs the card under it at once and queues the
// write; no provisional id, nothing to alias later. The write joins its
// request's commit.
func (b *storeBackend) createMinted(ctx context.Context, bd board.Board, e *boardEntry, in board.CreateInput) (board.Card, error) {
	in.ItemID = gitstore.MintID(in, time.Now())
	card := cardFromInput(in, in.ItemID)
	card.Author = board.ActorFrom(ctx)
	card.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	b.installCreated(ctx, e, card)
	b.enqueue(ctx, e, pendingOp{
		itemID: in.ItemID,
		kind:   "create",
		desc:   createDesc(card),
		apply: func(target *board.Board) {
			for _, c := range target.Cards {
				if c.ItemID == in.ItemID {
					return
				}
			}
			target.Cards = append(target.Cards, card)
		},
		exec: func(ctx context.Context) error {
			_, err := b.inner.CreateCard(ctx, bd, in)
			return err
		},
	})
	return card, nil
}

// createDesc is a create's commit subject: the card's title, or — a roster
// entry, whose title is its kind's marker — the entry it declares.
func createDesc(c board.Card) string {
	if name := gitstore.StubName(c); name != "" {
		return "create " + name
	}
	return "create «" + c.Title + "»"
}
