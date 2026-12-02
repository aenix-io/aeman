package board

import (
	"sort"
	"sync"
)

// Index is a board's cards by id and by parent, built ONCE for a reading
// that asks the hierarchy's questions of every card — a listing, a watch
// projection — so each answer costs a lookup and not a walk over the board.
// The free functions (Find, Lineage, LeafTasks, OnBacklog, …) give the
// same answers for one card at a time; a loop over a board of three
// thousand cards asking them of each card was three thousand walks of the
// board per question, and the listing paid it for every watcher. The index
// is a snapshot: a card added to the board after it was built is not in it.
type Index struct {
	cards    []Card         // board order, state cards included
	pos      map[string]int // id → place in the board order
	byID     map[string]Card
	children map[string][]Card // parent id → the cards under it, board order
	planning map[string]bool
	// reviewedBy is the person on the open review card of an original, by
	// the original's id: the first such card in board order, as the
	// resource's own walk found it.
	reviewedBy map[string]string
	// customers is the board's customer roster by id: a card may name an id
	// the roster no longer holds (a delete that raced an edit, a replayed
	// write), and such an id is nobody's (EffectiveCustomers).
	customers map[string]bool
	// dependents are the cards whose dependsOn names a card, by the
	// target's id, board order (N4, N5).
	dependents map[string][]Card
	// hasDeps is whether any card on the board waits for anything: a board
	// with none answers every dependency question without a walk.
	hasDeps bool

	// Answers worked out on first asking and kept for the index's life: a
	// listing asks them of every card, and a plan item's roll-up walks its
	// whole subtree. Guarded, since one index may serve several readers.
	memo sync.Mutex
	done map[string]bool
	cust map[string]customersAnswer
	held map[string][]Blocker
}

// customersAnswer is one card's effective and dependent customers on the
// whole board, as EffectiveCustomers and DependentCustomers both ask them.
type customersAnswer struct {
	ids  []string
	from []DependentCustomer
}

// NewIndex reads the board once.
func NewIndex(b Board) *Index {
	ix := &Index{
		cards:      b.Cards,
		byID:       make(map[string]Card, len(b.Cards)),
		pos:        make(map[string]int, len(b.Cards)),
		children:   map[string][]Card{},
		planning:   map[string]bool{},
		reviewedBy: map[string]string{},
		customers:  make(map[string]bool, len(b.Customers)),
		dependents: map[string][]Card{},
	}
	for _, cu := range b.Customers {
		ix.customers[cu.ID] = true
	}
	for i, c := range b.Cards {
		ix.byID[c.ItemID] = c
		ix.pos[c.ItemID] = i
		if c.Parent != "" {
			ix.children[c.Parent] = append(ix.children[c.Parent], c)
		}
		if IsPlanning(c) {
			ix.planning[c.ItemID] = true
		}
		for _, t := range c.DependsOn {
			ix.dependents[t] = append(ix.dependents[t], c)
			ix.hasDeps = true
		}
		if c.ReviewOf != "" && len(c.Assignees) > 0 && !Complete(c.Stage, c.Progress) {
			if _, seen := ix.reviewedBy[c.ReviewOf]; !seen {
				ix.reviewedBy[c.ReviewOf] = c.Assignees[0]
			}
		}
	}
	return ix
}

// Find is a card by id.
func (ix *Index) Find(id string) (Card, bool) {
	if id == "" {
		return Card{}, false
	}
	c, ok := ix.byID[id]
	return c, ok
}

// ParentOf is the card a card's `parent` names, if it is on the board.
func (ix *Index) ParentOf(c Card) (Card, bool) { return ix.Find(c.Parent) }

// IsSubtask is board.IsSubtask: a task whose parent is a task, or is not
// here at all (which a read board never holds: the reading drops it).
func (ix *Index) IsSubtask(c Card) bool { return IsSubtaskIn(c, ix.planning) }

// Lineage is board.Lineage: every ancestor, root first, bounded.
func (ix *Index) Lineage(c Card) []Card {
	const maxHops = 6 // goal, initiative, epic, task, subtask — and one to spare
	var up []Card
	seen := map[string]bool{c.ItemID: true}
	for cur := c; cur.Parent != "" && len(up) < maxHops; {
		p, ok := ix.Find(cur.Parent)
		if !ok || seen[p.ItemID] {
			break
		}
		seen[p.ItemID] = true
		up = append(up, p)
		cur = p
	}
	// Collected bottom-up; the breadcrumb reads top-down.
	for i, j := 0, len(up)-1; i < j; i, j = i+1, j-1 {
		up[i], up[j] = up[j], up[i]
	}
	return up
}

// EffectiveTeam is the team a card counts under (O3): its own, else the
// nearest ancestor's that has one. A task's own team always wins over an
// inherited one; nothing is written down the tree. A review card with no team of
// its own counts under its task's (O13).
func (ix *Index) EffectiveTeam(c Card) string {
	if c.Team != "" {
		return c.Team
	}
	if c.ReviewOf != "" {
		if task, ok := ix.Find(c.ReviewOf); ok && task.ReviewOf == "" {
			return ix.EffectiveTeam(task)
		}
	}
	up := ix.Lineage(c)
	for i := len(up) - 1; i >= 0; i-- {
		if up[i].Team != "" {
			return up[i].Team
		}
	}
	return ""
}

// EffectiveCustomers is the customers a card is for (O4): every ancestor's
// and its own, the ancestors' first, each once — a lower card adds to them
// and never overwrites them. A review card is for its task's (O6). An id the board's roster does not hold is left
// out: it names nobody (O5). Then the customers of the work that waits for
// it or for an ancestor, transitively (N5).
func (ix *Index) EffectiveCustomers(c Card) []string {
	return ix.customersOf(c).ids
}

// customersOf is one card's whole-board customer answer, worked out once.
func (ix *Index) customersOf(c Card) customersAnswer {
	ix.memo.Lock()
	a, ok := ix.cust[c.ItemID]
	ix.memo.Unlock()
	if ok {
		return a
	}
	a, whole := ix.wholeCustomers(c, map[string]bool{})
	if !whole {
		// A cycle a direct writer left (the server refuses one, N2): the
		// memoizing walk gave up at the first card met again, and the
		// linear walk — each card visited once — answers instead.
		ids, from := ix.effectiveCustomers(c, map[string]bool{c.ItemID: true}, nil)
		a = customersAnswer{ids: ids, from: from}
		ix.keepCustomers(c.ItemID, a)
	}
	return a
}

// wholeCustomers is customersOf's walk on the whole board, each card's
// answer kept as it is found: the cards that wait for a card hand it their
// own whole answers, so a dense board works each one out once, not once per
// card below or above it. onPath is the cards being worked out further up
// the walk — a cycle a direct writer left. Meeting one there ends the walk
// at once (whole is false) and nothing on the way is kept: going on would
// try every order of the cycle, factorial in its size. customersOf answers
// such a card by the linear walk instead.
func (ix *Index) wholeCustomers(c Card, onPath map[string]bool) (customersAnswer, bool) {
	ix.memo.Lock()
	a, ok := ix.cust[c.ItemID]
	ix.memo.Unlock()
	if ok {
		return a, true
	}
	// A review card is for its task's customers first (O6), the task's
	// whole answer — what waits for the task included.
	var first []string
	if c.ReviewOf != "" {
		if task, ok := ix.Find(c.ReviewOf); ok && task.ReviewOf == "" && !onPath[task.ItemID] {
			onPath[c.ItemID] = true
			ta, tWhole := ix.wholeCustomers(task, onPath)
			delete(onPath, c.ItemID)
			first = ta.ids
			if !tWhole {
				line := ix.lineCustomers(c, first)
				return customersAnswer{ids: line}, false
			}
		}
	}
	line := ix.lineCustomers(c, first)
	if !ix.hasDeps {
		a = customersAnswer{ids: line}
		ix.keepCustomers(c.ItemID, a)
		return a, true
	}
	onPath[c.ItemID] = true
	defer delete(onPath, c.ItemID)
	whole := true
	ids := line
	var from []DependentCustomer
	has := func(id string) bool {
		for _, x := range ids {
			if x == id {
				return true
			}
		}
		return false
	}
	ix.eachHolder(c, func(h Card) {
		for _, d := range ix.dependents[h.ItemID] {
			if !whole {
				return
			}
			if onPath[d.ItemID] {
				whole = false
				return
			}
			da, dWhole := ix.wholeCustomers(d, onPath)
			if !dWhole {
				whole = false
				return
			}
			for _, id := range da.ids {
				if !has(id) {
					ids = append(ids, id)
					from = append(from, DependentCustomer{Customer: id, From: d})
				}
			}
		}
	})
	a = customersAnswer{ids: ids, from: from}
	if whole {
		ix.keepCustomers(c.ItemID, a)
	}
	return a, whole
}

func (ix *Index) keepCustomers(id string, a customersAnswer) {
	ix.memo.Lock()
	if ix.cust == nil {
		ix.cust = map[string]customersAnswer{}
	}
	ix.cust[id] = a
	ix.memo.Unlock()
}

// lineCustomers is a card's customers by its own line (O4): every
// ancestor's and its own, ancestors first, each once, on the roster only,
// after the ones given (a review card's task's, O6) — walked in place,
// without a copy of a card.
func (ix *Index) lineCustomers(c Card, first []string) []string {
	out := append([]string(nil), first...)
	add := func(list []string) {
	next:
		for _, id := range list {
			if id == "" || !ix.customers[id] {
				continue
			}
			for _, x := range out {
				if x == id {
					continue next
				}
			}
			out = append(out, id)
		}
	}
	for _, i := range ix.lineIdx(c) {
		add(ix.cards[i].Customers)
	}
	add(c.Customers)
	return out
}

// eachHolder calls fn with every ancestor of c, top first, then c itself:
// the cards whose waiters hand c their customers (N5).
func (ix *Index) eachHolder(c Card, fn func(Card)) {
	for _, i := range ix.lineIdx(c) {
		fn(ix.cards[i])
	}
	fn(c)
}

// lineIdx is Lineage as places in the board's order, root first — the same
// walk, bounded the same way, without a copy of a card.
func (ix *Index) lineIdx(c Card) []int {
	var chain [8]int
	n := 0
	for cur := c; cur.Parent != "" && n < 6; {
		i, ok := ix.pos[cur.Parent]
		if !ok || ix.cards[i].ItemID == c.ItemID {
			break
		}
		for _, j := range chain[:n] {
			if j == i {
				ok = false
			}
		}
		if !ok {
			break
		}
		chain[n] = i
		n++
		cur = ix.cards[i]
	}
	out := make([]int, n)
	for k := range n {
		out[k] = chain[n-1-k]
	}
	return out
}

// OnRoster is the ids of the given ones the board's customer roster holds,
// in order: what a card's own customers read as (O5).
func (ix *Index) OnRoster(ids []string) []string {
	var out []string
	for _, id := range ids {
		if ix.customers[id] {
			out = append(out, id)
		}
	}
	return out
}

// HasPlanningAncestor is board.HasPlanningAncestor.
func (ix *Index) HasPlanningAncestor(c Card) bool {
	for _, a := range ix.Lineage(c) {
		if IsPlanning(a) {
			return true
		}
	}
	return false
}

// ChildrenOf is board.ChildrenOf: every card under the given one, planning
// cards and tasks alike, in board order.
func (ix *Index) ChildrenOf(id string) []Card {
	if id == "" {
		return nil
	}
	return ix.children[id]
}

// LeafTasks is board.LeafTasks: the tasks under a planning card through
// every level, a subtask and a review card not among them, in board order.
func (ix *Index) LeafTasks(id string) []Card {
	root, ok := ix.Find(id)
	if !ok || !IsPlanning(root) {
		return nil
	}
	// Down the planning cards only, collecting the tasks hung on each: the
	// subtree, not the board, so a roll-up costs what is under it.
	subtree := map[string]bool{id: true}
	var out []Card
	for frontier := []string{id}; len(frontier) > 0; {
		var next []string
		for _, pid := range frontier {
			for _, c := range ix.ChildrenOf(pid) {
				switch {
				case IsPlanning(c):
					if !subtree[c.ItemID] {
						subtree[c.ItemID] = true
						next = append(next, c.ItemID)
					}
				case c.ReviewOf == "":
					out = append(out, c)
				}
			}
		}
		frontier = next
	}
	sort.SliceStable(out, func(i, j int) bool { return ix.pos[out[i].ItemID] < ix.pos[out[j].ItemID] })
	return out
}

// HierarchyStatusAs is HierarchyStatus as a visitor who reads only some
// cards would compute it on their visible board (Visible): the walk goes
// down through the planning cards they can read, and counts the tasks and
// the marks they can read. A watch frame built over the whole board answers
// with it, so a stream tells a visitor no more than their listing does.
func (ix *Index) HierarchyStatusAs(c Card, can func(Card) bool) (status string, done, total int) {
	if !IsPlanning(c) {
		return "", 0, 0
	}
	leaves, marks := ix.rollUpItems(c, can, map[string]bool{})
	return hierarchyStatus(leaves, marks)
}

// HierarchyStatus is board.HierarchyStatus.
func (ix *Index) HierarchyStatus(c Card) (status string, done, total int) {
	return ix.HierarchyStatusAs(c, func(Card) bool { return true })
}

// DoneByMarks reports a planning card that is done by MARKS alone (H16): no
// task under it, and at least one plan item in its subtree — itself
// included — marked done with nothing under it. Such a card answers the
// Strategy board's Done filter by itself, having no task to answer for it.
func (ix *Index) DoneByMarks(c Card) bool {
	if !IsPlanning(c) {
		return false
	}
	leaves, marks := ix.rollUpItems(c, func(Card) bool { return true }, map[string]bool{})
	return len(leaves) == 0 && marks > 0
}

// rollUpItems is what a planning card's roll-up counts (H5, H16): its leaf
// tasks, and the plan items of its subtree, itself included, MARKED DONE
// (doneAt) with nothing under them — no leaf task and no other such mark.
// A mark is one finished item. A mark over work counts for nothing: the
// work decides, so a task filed under a finished epic reopens it without a
// write, and the epic is finished again once that work is.
func (ix *Index) rollUpItems(p Card, can func(Card) bool, seen map[string]bool) (leaves []Card, marks int) {
	seen[p.ItemID] = true
	for _, k := range ix.ChildrenOf(p.ItemID) {
		switch {
		case !can(k):
		case IsPlanning(k):
			if !seen[k.ItemID] {
				l, m := ix.rollUpItems(k, can, seen)
				leaves = append(leaves, l...)
				marks += m
			}
		case k.ReviewOf == "":
			leaves = append(leaves, k)
		}
	}
	if len(leaves) == 0 && marks == 0 && p.DoneAt != "" {
		marks = 1
	}
	return leaves, marks
}

// OnBacklog is board.OnBacklog with the subtask question answered by the
// index.
func (ix *Index) OnBacklog(c Card) bool { return OnBacklog(c, ix.IsSubtask) }

// ReviewedBy is the person on the card's open review card, or "" — what
// `status.reviewedBy` carries.
func (ix *Index) ReviewedBy(c Card) string { return ix.reviewedBy[c.ItemID] }

// hierarchyStatus is the standing a set of leaf tasks gives their planning
// card (H5, amended with K16), with the marks that count (H16) as
// finished items: NO ITEMS when there are none; DONE when every
// one is complete; IN PROGRESS when any open one is in work (a date or a
// sprint, not parked); BACKLOG when there are open ones and none is in work.
// Progress, a person or a stage do not count by themselves: a
// parked task at 49% is waiting, not being worked — and the Strategy board's
// UNASSIGNED, which takes tasks out of work, shows on the plan item above
// them.
func hierarchyStatus(leaves []Card, marks int) (status string, done, total int) {
	inWork := 0
	total, done = marks, marks
	for _, t := range leaves {
		total++
		switch {
		case Complete(t.Stage, t.Progress):
			done++
		case InWork(t) && !InBacklog(t):
			inWork++
		}
	}
	switch {
	case total == 0:
		return HierarchyNoItems, 0, 0
	case done == total:
		return HierarchyDone, done, total
	case inWork > 0:
		return HierarchyInProgress, done, total
	}
	return HierarchyBacklog, done, total
}
