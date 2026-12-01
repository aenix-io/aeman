package board

// A visitor's board is the union of the domains they can read (G17). The
// server reads every domain and evaluates every rule on the whole board —
// sprint pointers, carry-over, the sweep — then hands each visitor the part
// they may see. Filtering is therefore a projection of the full board, never
// a different board: an unreadable domain is absent, not empty.

// IsStateTitle reports whether a title marks a roster stub — the hidden cards
// NewBoard splits out of the card rows.
func IsStateTitle(title string) bool {
	return title == SprintStateTitle
}

// Visible is the board as a visitor who can read only some domains sees it.
// Cards and teams of an unreadable domain are absent. A card whose team is unreadable stays, under its team name — the
// team's order slot and sprint pointer do not. An entry with no recorded
// domain belongs to the primary. The input is not modified.
func Visible(b Board, primary string, readable func(domain string) bool) Board {
	return project(b, primary, readable, nil, nil)
}

// VisibleTo is Visible narrowed by the board's access policy for one login
// (docs/design/access.md): of the readable domains' cards, those the policy
// lets the login view — each decided on the WHOLE board, where its team and
// its place are known — and of their teams, those the login may see. With
// no policy it is Visible. The policy rides the projection, so a write is
// decided off the policy the read was.
func VisibleTo(b Board, primary string, readable func(domain string) bool, login string) Board {
	p := b.Access
	if p == nil || p.Admin(login) {
		return Visible(b, primary, readable)
	}
	ix := NewIndex(b)
	return project(b, primary, readable,
		func(c Card) bool { return p.CanCard(login, ix, c, VerbView) },
		func(team string) bool { return p.TeamVisible(login, team) })
}

// project is the shared body: a card is kept when its domain is readable
// and keep (if any) says so, a team when its domain is readable and team
// (if any) says so.
func project(b Board, primary string, readable func(domain string) bool, keep func(Card) bool, team func(string) bool) Board {
	can := func(d string) bool {
		if d == "" {
			d = primary
		}
		return readable(d)
	}
	entry := func(id string) bool { return can(b.Domains[id]) }
	seesTeam := func(name, id string) bool { return entry(id) && (team == nil || team(name)) }

	v := b
	v.Cards = filterCards(b.Cards, func(c Card) bool { return can(c.Domain) && (keep == nil || keep(c)) })
	// What a visitor cannot read still locks what they can (N4): the whole
	// board's blocker count is recorded for every kept card that has any,
	// so the resource can count the ones it cannot name.
	// One index over the whole board, and only when something waits: a
	// board on which nothing does pays nothing for the count.
	v.BlockerTotals = nil
	v.UndoneTargets = nil
	v.JudgedWhole = false
	if len(v.Cards) < len(b.Cards) && anyDependsOn(b.Cards) {
		v.JudgedWhole = true
		ix := NewIndex(b)
		for _, c := range v.Cards {
			if n := len(ix.Blockers(c)); n > 0 {
				if v.BlockerTotals == nil {
					v.BlockerTotals = map[string]int{}
				}
				v.BlockerTotals[c.ItemID] = n
			}
		}
		for _, c := range b.Cards {
			for _, id := range c.DependsOn {
				if t, ok := ix.Find(id); ok && !ix.Done(t) {
					if v.UndoneTargets == nil {
						v.UndoneTargets = map[string]bool{}
					}
					v.UndoneTargets[id] = true
				}
			}
		}
	}

	v.TeamOrder = nil
	v.SprintStates = map[string]SprintState{}
	hiddenEntry := map[string]bool{}
	for _, name := range b.TeamOrder {
		st, ok := b.SprintStates[name]
		if ok && !seesTeam(name, st.ItemID) {
			continue
		}
		if !ok && team != nil && !team(name) {
			continue
		}
		v.TeamOrder = append(v.TeamOrder, name)
	}
	for name, st := range b.SprintStates {
		if seesTeam(name, st.ItemID) {
			v.SprintStates[name] = st
		} else if entry(st.ItemID) {
			hiddenEntry[st.ItemID] = true
		}
	}

	if b.Domains != nil {
		v.Domains = map[string]string{}
		for id, d := range b.Domains {
			if can(d) && !hiddenEntry[id] {
				v.Domains[id] = d
			}
		}
	}
	return v
}

func filterCards(cards []Card, keep func(Card) bool) []Card {
	if cards == nil {
		return nil
	}
	out := make([]Card, 0, len(cards))
	for _, c := range cards {
		if keep(c) {
			out = append(out, c)
		}
	}
	return out
}

// boardResolver answers DomainOf's questions from a board snapshot: cards by
// their own Domain, teams by the roster's.
type boardResolver struct {
	b       Board
	primary string
}

// Resolver is a DomainResolver over a board snapshot, for deciding where a
// card WOULD live after a change — the write check of a move needs the
// destination before anything is written.
func Resolver(b Board, primary string) DomainResolver {
	return boardResolver{b: b, primary: primary}
}

func (r boardResolver) or(d string) string {
	if d == "" {
		return r.primary
	}
	return d
}

func (r boardResolver) CardDomain(id string) (string, bool) {
	for _, c := range r.b.Cards {
		if c.ItemID == id {
			return r.or(c.Domain), true
		}
	}
	return "", false
}

func (r boardResolver) TeamDomain(name string) (string, bool) {
	st, ok := r.b.SprintStates[name]
	if !ok {
		return "", false
	}
	return r.or(r.b.Domains[st.ItemID]), true
}

// anyDependsOn reports cards of which one at least waits for another.
func anyDependsOn(cards []Card) bool {
	for _, c := range cards {
		if len(c.DependsOn) > 0 {
			return true
		}
	}
	return false
}
