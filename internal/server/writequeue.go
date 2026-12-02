package server

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aenix-io/aeman/pkg/board"
	"github.com/aenix-io/aeman/pkg/gitstore"
)

// The write-behind queue: a mutation is applied to the shared board cache
// immediately (the response and every watcher see it at once) and the actual
// write is queued and committed in the background. Only a write that fails
// rolls the board back — by reloading it from the branch tip (the authority)
// and telling every client what happened.
//
// pendingOp is one queued write. The change is already live in the cache;
// exec pushes it upstream, and apply re-imposes it onto a freshly loaded
// board — a full reload must not undo changes the tree has not seen yet.
type pendingOp struct {
	// key coalesces queued writes, DeltaFIFO-style: a new op replaces a
	// not-yet-executing queued op with the same key in place, so dragging a
	// slider five times costs one GitHub write carrying the final value.
	// "" never coalesces.
	key string
	// compose chains the replaced op's apply before this op's on coalesce:
	// body ops are DELTAS (append a note, log an event, set the description),
	// so a reload replay must re-impose all of them, not just the newest —
	// while their shared exec writes the final cached state once either way.
	compose bool
	// desc names the operation for the sync-error message ("set progress on
	// «title»").
	desc  string
	apply func(bd *board.Board)
	exec  func(ctx context.Context) error
	// itemID names the card the op writes, so a FAILED write can drop that
	// card's recent-guard before the rollback reload (or the guard would keep
	// re-imposing the value the backend just refused).
	itemID string
	// kind is the coalescing kind ("progress", "stage", …), kept apart from
	// key so the git commit can be named after it.
	kind string
	// action is the request the op belongs to (git backend): consecutive ops
	// of one action drain under one scope and become one commit.
	action actionRef
	// group names the run of the group this op belongs to (Aeman-Group):
	// set on a group's leader when it runs, and on every op of the group
	// when it is put back; restores counts how often it was put back after
	// the store was restored under it, and rerunSince is when it first ran
	// (retryAfterRestore).
	group      string
	restores   int
	rerunSince time.Time
	// actor is the login behind the op — part of the coalescing key, so two
	// people on one slider are two commits, and the commit's author.
	actor string
	// notBefore delays a coalescable op so the next value of the same
	// gesture can replace it before it commits (coalesceWindow).
	notBefore time.Time
}

// enqueue applies the op to the cache (the caller already did that part),
// appends it to the board's queue and makes sure a drain worker is running.
// A queued (not yet executing) op with the same key is replaced in place —
// its slot keeps the FIFO position, its payload becomes the newest value.
// The context is detached so the upstream write survives the request.
func (b *storeBackend) enqueue(ctx context.Context, e *boardEntry, op pendingOp) {
	bctx := context.WithoutCancel(ctx)
	op.action = actionFrom(ctx)
	op.actor = board.ActorFrom(ctx)
	if op.key != "" {
		// Two people on one slider are two writes, both attributed — never
		// one silently overwriting the other.
		op.key += "@" + op.actor
	}
	if b.git != nil && op.kind == "progress" {
		// A drag is many writes for one intent: hold the commit open for
		// the next value. Order per card is kept — the queue is FIFO — so an
		// action that follows on the same card still commits after it.
		op.notBefore = time.Now().Add(coalesceWindow)
	}
	e.mu.Lock()
	start := b.enqueueLocked(bctx, e, op)
	e.mu.Unlock()
	start()
}

// enqueueLocked is enqueue for a caller that already holds e.mu — one whose
// change to the cache and place in the queue must be one step, so two
// writes land in the queue in the order the cache took them (an ordering
// action's absolute keys: the later plan must also be the later write). It
// returns what to run once the lock is let go.
func (b *storeBackend) enqueueLocked(ctx context.Context, e *boardEntry, op pendingOp) func() {
	bctx := context.WithoutCancel(ctx)
	if op.action.ID == "" {
		op.action = actionFrom(ctx)
	}
	if op.actor == "" {
		op.actor = board.ActorFrom(ctx)
	}
	merged := false
	if op.key != "" {
		// Coalesce only past the last op of ANOTHER kind on this card: once
		// an action on the card sits behind the earlier value, that value
		// must commit first — slider→100 then send-to-review commits the
		// 100, then the review's clamp, never the review over a stale 100.
		// Another actor's write of the same kind does not block: two people
		// on one slider are two coalesced writes, one each.
		barrier := -1
		for i := range e.pending {
			if op.itemID != "" && e.pending[i].itemID == op.itemID && e.pending[i].kind != op.kind {
				barrier = i
			}
			// An op put back for a rerun keeps its place and its group: a
			// newer write merged into it would run as a different group.
			if !e.pending[i].rerunSince.IsZero() {
				barrier = i
			}
		}
		for i := range e.pending {
			if e.pending[i].key == op.key && i > barrier {
				if op.compose {
					prev, next := e.pending[i].apply, op.apply
					op.apply = func(bd *board.Board) {
						prev(bd)
						next(bd)
					}
				}
				e.pending[i] = op
				merged = true
				break
			}
		}
	}
	if !merged {
		e.pending = append(e.pending, op)
		e.queueChanged()
	}
	// A request's writes wait for the request. The worker takes every queued
	// op that shares the action and commits them together, so starting it
	// mid-request splits one action across two commits — see holdAction.
	starting := !e.draining && !b.actionHeld(op.action.ID)
	if starting {
		e.draining = true
	}
	return func() {
		if starting {
			go b.drain(bctx, e)
		} else {
			b.rememberHeld(op.action.ID, bctx, e)
		}
	}
}

// nameAction gives a request's commit its subject, in place of the first
// write's own: a gesture over many cards — UNASSIGNED under a plan item —
// is one commit, and naming it after whichever card was written first says
// nothing of what was done. Set while the request holds the queue; taken by
// the group that commits it.
func (b *storeBackend) nameAction(id, summary string) {
	if id == "" || summary == "" {
		return
	}
	b.heldMu.Lock()
	defer b.heldMu.Unlock()
	if b.summaries == nil {
		b.summaries = map[string]string{}
	}
	b.summaries[id] = summary
}

// takeActionName is the subject nameAction set for a request, once.
func (b *storeBackend) takeActionName(id string) string {
	if id == "" {
		return ""
	}
	b.heldMu.Lock()
	defer b.heldMu.Unlock()
	s := b.summaries[id]
	delete(b.summaries, id)
	return s
}

// holdAction says a request is still making its writes: the queue keeps them
// and starts no worker until releaseAction. Only the HTTP action middleware
// holds; every other writer (the sweep, the title pass, MCP) drains at once,
// as it always did.
func (b *storeBackend) holdAction(id string) {
	if id == "" {
		return
	}
	b.heldMu.Lock()
	defer b.heldMu.Unlock()
	if b.held == nil {
		b.held = map[string]*heldAction{}
	}
	b.held[id] = &heldAction{}
}

// actionHeld reports a request still making its writes.
func (b *storeBackend) actionHeld(id string) bool {
	if id == "" {
		return false
	}
	b.heldMu.Lock()
	defer b.heldMu.Unlock()
	_, ok := b.held[id]
	return ok
}

// rememberHeld notes the board a held action queued into, so releasing it
// starts that board's worker.
func (b *storeBackend) rememberHeld(id string, ctx context.Context, e *boardEntry) {
	b.heldMu.Lock()
	defer b.heldMu.Unlock()
	h, ok := b.held[id]
	if !ok {
		return
	}
	if h.entries == nil {
		h.entries = map[*boardEntry]context.Context{}
	}
	h.entries[e] = ctx
}

// releaseAction ends the hold and starts the worker on every board the
// request wrote to. A request that wrote nothing releases nothing.
func (b *storeBackend) releaseAction(id string) {
	if id == "" {
		return
	}
	b.heldMu.Lock()
	h, ok := b.held[id]
	delete(b.held, id)
	b.heldMu.Unlock()
	if !ok {
		return
	}
	for e, ctx := range h.entries {
		e.mu.Lock()
		starting := !e.draining && len(e.pending) > 0
		if starting {
			e.draining = true
		}
		e.mu.Unlock()
		if starting {
			go b.drain(ctx, e)
		}
	}
}

// waitOrStop waits out a drain's pause and says whether to go on. A worker
// that stops on its context clears draining, or no later write starts
// another.
func waitOrStop(ctx context.Context, e *boardEntry, wait time.Duration) bool {
	select {
	case <-time.After(wait):
		return true
	case <-ctx.Done():
		e.mu.Lock()
		e.draining = false
		e.mu.Unlock()
		return false
	}
}

// drain pushes queued writes upstream one at a time (FIFO keeps dependent
// changes to one card in order). A write that fails is dropped: every client
// is told, and the board is reloaded so the cache — with the remaining queue
// replayed on top — matches reality again.
func (b *storeBackend) drain(ctx context.Context, e *boardEntry) {
	for {
		e.mu.Lock()
		if len(e.pending) == 0 {
			e.draining = false
			e.mu.Unlock()
			return
		}
		// Pop before executing (so a same-key enqueue cannot coalesce into an
		// op already on the wire) and keep it visible as in-flight — the
		// counter and reload replays must still cover it.
		op := e.pending[0]
		if wait := time.Until(op.notBefore); wait > 0 {
			// A coalescable write is still collecting values; every op
			// behind it waits too, which is what keeps the card's order.
			e.mu.Unlock()
			if !waitOrStop(ctx, e, wait) {
				return
			}
			continue
		}
		e.pending = e.pending[1:]
		if op.group == "" {
			op.group = gitstore.NewID(time.Now())
		}
		e.inflight = &op
		e.mu.Unlock()

		gen, started := b.restoreGen(), time.Now()
		taken, err := b.execGroup(ctx, e, op)
		if err != nil {
			if again, wait := b.retryAfterRestore(ctx, e, taken, gen, started); again {
				if !waitOrStop(ctx, e, wait) {
					return
				}
				continue
			}
		}

		e.mu.Lock()
		e.inflight = nil
		e.queueChanged()
		boardID := e.board.Board
		if err != nil {
			e.syncError(fmt.Sprintf("%s failed: %v", op.desc, err))
			if errors.Is(err, gitstore.ErrJournalWrite) || errors.Is(err, gitstore.ErrJournalFull) {
				// The clients' error frame is all the queue says otherwise,
				// and this one is the operator's to fix: the state directory.
				b.store.logger().Warn("a write was refused: the journal of writes not pushed yet could not take it",
					"board", storeKey(e.board.Board), "write", op.desc, "err", err)
			}
			e.loaded = false
			// The failed writes' cards must NOT keep outweighing the reload:
			// the backend refused them, so its truth wins for every card the
			// group touched — a refused delete included, whose card the
			// reload brings back at once instead of after the grace window.
			for _, t := range taken {
				if t.itemID != "" {
					delete(e.recentCards, t.itemID)
					delete(e.recentGone, t.itemID)
				}
			}
			e.recentMove = time.Time{}
		}
		e.mu.Unlock()
		if err != nil {
			// Reload now (not on the next read) so every open board rolls
			// back to the backend's reality right away; the remaining queue
			// is replayed on top by install.
			_, _ = b.LoadBoard(ctx, boardID)
		}
	}
}

// retryAfterRestore puts a failed group back at the head of the queue when
// the store went away under it and a restore brought it back (G90): one
// that happened while the group ran (gen moved), or the one storeLost runs
// now. Running it again is the write the caller was told was kept; rolling
// it back would be the lie. A group over several domains may have taken its
// share in one of them before the loss — kept there, or brought back by the
// journal — so the rerun carries the group's id and when it started
// (Group, RerunSince), and a domain whose history already has that group
// takes no second commit, which would repeat a delta like an appended note. A group that
// keeps meeting a lost store is given up after restoreRetries.
func (b *storeBackend) retryAfterRestore(ctx context.Context, e *boardEntry, taken []pendingOp, gen int64, started time.Time) (bool, time.Duration) {
	if b.git == nil || taken[0].restores >= restoreRetries {
		return false, 0
	}
	lost := b.git.storeLost()
	switch {
	case lost != nil && b.git.latched() == nil:
		// A restore waiting for the remote: the group keeps its place and
		// waits with it, since rolling back a write the caller was told was
		// kept loses it. Only the directory another process took gives up.
		b.putBack(e, taken, started, false)
		return true, restoreWaitPoll
	case lost != nil, b.restoreGen() == gen:
		return false, 0
	}
	b.putBack(e, taken, started, true)
	// The restore re-read the board while the group was off the queue;
	// reading it again puts the group's values back on top.
	if rerr := b.reloadFromTip(ctx, e); rerr != nil {
		b.git.log.Warn("re-read the board after a restore", "err", rerr)
	}
	return true, 0
}

// putBack returns a group to the head of its queue under its own id, for a
// rerun that takes exactly it (execGroup); restored counts one more restore
// the group met.
func (b *storeBackend) putBack(e *boardEntry, taken []pendingOp, started time.Time, restored bool) {
	for i := range taken {
		if restored {
			taken[i].restores++
		}
		taken[i].group = taken[0].group
		if taken[i].rerunSince.IsZero() {
			taken[i].rerunSince = started
		}
	}
	e.mu.Lock()
	e.inflight = nil
	e.pending = append(taken, e.pending...)
	e.queueChanged()
	e.mu.Unlock()
}

// restoreWaitPoll is how often a group waiting on a restore asks again; the
// restore itself paces its attempts (restoreRetryMin up to restoreRetryMax).
const restoreWaitPoll = time.Second

const restoreRetries = 3

func (b *storeBackend) restoreGen() int64 {
	if b.git == nil {
		return 0
	}
	return b.git.restoreGen()
}

// unsynced counts the writes GitHub has not confirmed yet, the in-flight one
// included. The caller holds e.mu.
func (e *boardEntry) unsynced() int {
	n := len(e.pending)
	if e.inflight != nil {
		n++
	}
	return n
}

// queueChanged tells every watcher how many writes are still unsynced; the
// UI shows the number and hides it at zero. The caller holds e.mu.
func (e *boardEntry) queueChanged() {
	frame := watchFrame{Type: "MODIFIED", Kind: "Queue", Object: map[string]int{
		"pending": e.unsynced(),
	}}
	for sub := range e.watchers {
		sub.send(frame)
	}
}

// syncError announces a write that was lost after retries. No echo
// suppression: the originator needs the rollback most of all. The caller
// holds e.mu.
func (e *boardEntry) syncError(message string) {
	frame := watchFrame{Type: "ERROR", Kind: "SyncError", Object: map[string]string{
		"message": message,
	}}
	for sub := range e.watchers {
		sub.send(frame)
	}
}

// mutateCard applies fn to the cached card, announces the change and queues
// the upstream write: the instant half of a write-behind field mutation.
// kind builds the coalescing key (kind per card; "" never coalesces),
// desc/exec describe and perform the GitHub write; origin echo suppression
// matches the direct-mutation path.
func (b *storeBackend) mutateCard(ctx context.Context, bd board.Board, itemID, kind, desc string, fn func(c *board.Card), exec func(ctx context.Context) error) {
	b.mutateCardOp(ctx, bd, itemID, kind, desc, false, fn, exec)
}

// mutateCardOp is mutateCard with an explicit compose choice (see pendingOp).
func (b *storeBackend) mutateCardOp(ctx context.Context, bd board.Board, itemID, kind, desc string, compose bool, fn func(c *board.Card), exec func(ctx context.Context) error) {
	e := b.store.entry(storeKey(bd.Board))
	apply := func(target *board.Board) {
		for i := range target.Cards {
			if target.Cards[i].ItemID == itemID {
				fn(&target.Cards[i])
				return
			}
		}
	}
	e.mu.Lock()
	apply(&e.board)
	for i := range e.board.Cards {
		if e.board.Cards[i].ItemID == itemID {
			e.markRecent(itemID)
			e.cardChanged(echoOrigin(ctx, itemID), e.board.Cards[i], "MODIFIED")
			break
		}
	}
	e.mu.Unlock()
	key := ""
	if kind != "" {
		key = kind + ":" + itemID
	}
	b.enqueue(ctx, e, pendingOp{key: key, kind: kind, desc: desc, compose: compose, apply: apply, exec: exec, itemID: itemID})
}

// waitDrained blocks until every board's write-behind queue is empty or the
// context expires — the shutdown path calls it so a restart does not drop
// changes users already saw applied. It returns how many writes are STILL
// unsynced: 0 when the queue emptied, and the count that remains when the
// deadline came first.
//
// It used to return nothing, and that was the whole of a data-loss bug. The
// two outcomes are not alike — one means every change is now a commit, the
// other means some change exists only in this process's memory and is about
// to be dropped — and a caller that cannot tell them apart reports success
// for both. The queue wedges when a network fetch holds the apply lock (a
// laptop that slept, a half-open socket to the forge), so this is not a
// theoretical branch: it is what a stop during a network stall does.
func (s *boardStore) waitDrained(ctx context.Context) int {
	for {
		s.mu.Lock()
		pending, working := 0, false
		for _, e := range s.entries {
			e.mu.Lock()
			pending += e.unsynced()
			// A worker still running past an empty queue is re-reading the
			// board after a failed write; drained means it has finished.
			working = working || e.draining
			e.mu.Unlock()
		}
		s.mu.Unlock()
		if pending == 0 && !working {
			return 0
		}
		select {
		case <-ctx.Done():
			return pending
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// cardRef names a card for sync-error messages.
func cardRef(c board.Card) string {
	if c.Title == "" {
		return c.ItemID
	}
	return "«" + c.Title + "»"
}
