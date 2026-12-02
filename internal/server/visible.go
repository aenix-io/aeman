package server

import (
	"context"
	"fmt"
	"time"

	"github.com/aenix-io/aeman/pkg/board"
	"github.com/aenix-io/aeman/pkg/boardservice"
	"github.com/aenix-io/aeman/pkg/gitstore"
)

// visibleBackend is the store's backend as one visitor may use it (G17,
// G25): reads are projected onto the domains the request's rights can read —
// an unreadable primary is no board at all — and every write checks write
// access on the domain it targets, the destination of a move included. The
// rights ride the context (accessMiddleware, the MCP middleware); a context
// without rights is unrestricted, which only the server's own callers have.
type visibleBackend struct {
	boardservice.Backend
	primary string
	domains []string // every configured domain, primary first
}

// chosen is the caller's domain choice for a new team:
// the input's, else the context's, else the primary — and an unknown name
// is refused here, as a bad request, before any right is checked.
func (v *visibleBackend) chosen(ctx context.Context, explicit string) (string, error) {
	d := explicit
	if d == "" {
		d = board.DomainFrom(ctx)
	}
	if d == "" {
		return v.primary, nil
	}
	for _, name := range v.domains {
		if name == d {
			return d, nil
		}
	}
	return "", fmt.Errorf("%w: %q", gitstore.ErrUnknownDomain, d)
}

// full is the whole board, for deciding domains: the visible board cannot
// name the domain of what the visitor does not see, and a move's
// destination may be exactly that.
func (v *visibleBackend) full(ctx context.Context, bd board.Board) (board.Board, error) {
	if rightsFrom(ctx) == nil {
		return bd, nil
	}
	return v.Backend.LoadBoard(ctx, bd.Board)
}

// LoadBoard is the visitor's projection of the board.
func (v *visibleBackend) LoadBoard(ctx context.Context, boardID string) (board.Board, error) {
	bd, err := v.Backend.LoadBoard(ctx, boardID)
	if err != nil {
		return board.Board{}, err
	}
	r := rightsFrom(ctx)
	if r == nil {
		return bd, nil
	}
	if !r.canRead(v.primary) {
		return board.Board{}, boardservice.ErrForbidden
	}
	return board.VisibleTo(bd, v.primary, r.readable, r.login), nil
}

// pastUnderToday projects a past board under TODAY's policy: a visitor
// taken off a private team does not keep reading its history, and one let
// in reads it whole. A team's entry is looked up by the name it has now.
func (v *visibleBackend) pastUnderToday(ctx context.Context, past board.Board, r *domainRights) (board.Board, error) {
	p, err := v.policy(ctx, board.Board{Board: past.Board})
	if err != nil {
		return board.Board{}, err
	}
	past.Access = p
	return board.VisibleTo(past, v.primary, r.readable, r.login), nil
}

// LoadBoardAsOf projects a PAST day's board the same way as the live one: a
// domain the visitor cannot read was not theirs to see that day either, and
// history is no way around that (G17).
func (v *visibleBackend) LoadBoardAsOf(ctx context.Context, boardID string, at time.Time) (board.Board, bool, error) {
	r, ok := v.Backend.(boardservice.AsOfReader)
	if !ok {
		return board.Board{}, false, boardservice.ErrNoHistory
	}
	bd, ok, err := r.LoadBoardAsOf(ctx, boardID, at)
	if err != nil || !ok {
		return board.Board{}, ok, err
	}
	rights := rightsFrom(ctx)
	if rights == nil {
		return bd, true, nil
	}
	if !rights.canRead(v.primary) {
		return board.Board{}, false, boardservice.ErrForbidden
	}
	bd, err = v.pastUnderToday(ctx, bd, rights)
	return bd, err == nil, err
}

// LoadBoardOfDay projects a day's board exactly as LoadBoardAsOf projects a
// moment's: what the visitor could not read that day is not theirs now.
func (v *visibleBackend) LoadBoardOfDay(ctx context.Context, boardID string, from, to time.Time) (board.Board, bool, error) {
	r, ok := v.Backend.(boardservice.DayReader)
	if !ok {
		return v.LoadBoardAsOf(ctx, boardID, to)
	}
	bd, held, err := r.LoadBoardOfDay(ctx, boardID, from, to)
	if err != nil || !held {
		return board.Board{}, held, err
	}
	rights := rightsFrom(ctx)
	if rights == nil {
		return bd, true, nil
	}
	if !rights.canRead(v.primary) {
		return board.Board{}, false, boardservice.ErrForbidden
	}
	bd, err = v.pastUnderToday(ctx, bd, rights)
	return bd, err == nil, err
}

// LoadCards omits what the visitor cannot read.
func (v *visibleBackend) LoadCards(ctx context.Context, bd board.Board, ids []string) ([]board.Card, error) {
	cards, err := v.Backend.LoadCards(ctx, bd, ids)
	if err != nil {
		return nil, err
	}
	r := rightsFrom(ctx)
	if r == nil {
		return cards, nil
	}
	p, err := v.policy(ctx, bd)
	if err != nil {
		return nil, err
	}
	sees := r.cardSeer(p, func() *board.Index {
		whole, err := v.Backend.LoadBoard(ctx, bd.Board)
		if err != nil {
			return board.NewIndex(board.Board{})
		}
		return board.NewIndex(whole)
	})
	out := make([]board.Card, 0, len(cards))
	for _, c := range cards {
		if sees(c) {
			out = append(out, c)
		}
	}
	return out, nil
}

// domainOf is the domain a card is in — its own, or by the rule for a stub
// or a card the cache has not stamped.
func (v *visibleBackend) domainOf(ctx context.Context, bd board.Board, c board.Card) (string, error) {
	if c.Domain != "" {
		return c.Domain, nil
	}
	whole, err := v.full(ctx, bd)
	if err != nil {
		return "", err
	}
	for _, k := range whole.Cards {
		if k.ItemID == c.ItemID && k.Domain != "" {
			return k.Domain, nil
		}
	}
	if d, ok := whole.Domains[c.ItemID]; ok {
		return d, nil
	}
	if board.IsStateTitle(c.Title) {
		return v.primary, nil
	}
	if d := board.DomainOf(c, board.Resolver(whole, v.primary)); d != "" {
		return d, nil
	}
	return v.primary, nil
}

// write checks the visitor may write the card's domain, and that the
// board's access policy lets them edit the card.
func (v *visibleBackend) write(ctx context.Context, bd board.Board, c board.Card) error {
	if err := v.writeDomain(ctx, bd, c); err != nil {
		return err
	}
	return v.editable(ctx, bd, c, nil)
}

// writeDomain is the forge's half of write: the card's domain writable.
func (v *visibleBackend) writeDomain(ctx context.Context, bd board.Board, c board.Card) error {
	r := rightsFrom(ctx)
	if r == nil {
		return nil
	}
	d, err := v.domainOf(ctx, bd, c)
	if err != nil {
		return err
	}
	if !r.canWrite(d) {
		return boardservice.ErrForbidden
	}
	return nil
}

// writeMove checks both domains of a change that may re-file the card: where
// it is, and where the rule puts it after the change.
func (v *visibleBackend) writeMove(ctx context.Context, bd board.Board, c board.Card, change func(*board.Card)) error {
	r := rightsFrom(ctx)
	if r == nil {
		return nil
	}
	if err := v.writeDomain(ctx, bd, c); err != nil {
		return err
	}
	if board.IsStateTitle(c.Title) {
		// A team's own entry: a rename is the roster's, the admins'.
		return v.editable(ctx, bd, c, nil)
	}
	if err := v.editable(ctx, bd, c, change); err != nil {
		return err
	}
	whole, err := v.full(ctx, bd)
	if err != nil {
		return err
	}
	after := c
	change(&after)
	to := board.DomainOf(after, board.Resolver(whole, v.primary))
	if !r.canWrite(to) {
		return boardservice.ErrForbidden
	}
	return nil
}

func (v *visibleBackend) CreateCard(ctx context.Context, bd board.Board, in board.CreateInput) (board.Card, error) {
	if r := rightsFrom(ctx); r != nil {
		whole, err := v.full(ctx, bd)
		if err != nil {
			return board.Card{}, err
		}
		probe := cardFromInput(in, "")
		var target string
		if in.Title == board.SprintStateTitle {
			// The caller's choice, default the primary.
			if target, err = v.chosen(ctx, in.Domain); err != nil {
				return board.Card{}, err
			}
		} else {
			target = board.DomainOf(probe, board.Resolver(whole, v.primary))
		}
		if !r.canWrite(target) {
			return board.Card{}, boardservice.ErrForbidden
		}
		if in.Title == board.SprintStateTitle {
			// Declaring a team is the roster's.
			if err := v.adminOnly(ctx, bd); err != nil {
				return board.Card{}, err
			}
		} else if p, login, err := v.restricted(ctx, bd); err != nil {
			return board.Card{}, err
		} else if p != nil {
			if err := v.editableAs(p, login, whole, probe); err != nil {
				return board.Card{}, err
			}
		}
		// The decided domain rides the input, so the optimistic copy the
		// cache hands out carries it from the first frame; the backend
		// applies the same rule and lands the file there.
		in.Domain = target
	}
	return v.Backend.CreateCard(ctx, bd, in)
}

func (v *visibleBackend) DeleteCard(ctx context.Context, bd board.Board, card board.Card) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.DeleteCard(ctx, bd, card)
}

func (v *visibleBackend) MoveCard(ctx context.Context, bd board.Board, card board.Card, afterID string) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.MoveCard(ctx, bd, card, afterID)
}

// Reorder is an ordering action as a visitor may make it: every card the
// plan re-keys must be one they may write, or nothing is written — a mass
// move is applied whole or refused (WriteChecker's rule). The plan runs over
// the WHOLE board: keys interleave across repositories, hidden cards
// included, and a key between two cards must know both.
func (v *visibleBackend) Reorder(ctx context.Context, bd board.Board, plan board.Planner) ([]board.RankChange, error) {
	r := rightsFrom(ctx)
	if r == nil {
		return v.Backend.Reorder(ctx, bd, plan)
	}
	return v.Backend.Reorder(ctx, bd, func(whole board.Board) ([]board.RankChange, error) {
		// Under the store's lock: the domain is read off the board in hand,
		// never by a load (which would wait on that lock).
		domainOf := func(c board.Card) string {
			if c.Domain != "" {
				return c.Domain
			}
			if d := board.DomainOf(c, board.Resolver(whole, v.primary)); d != "" {
				return d
			}
			return v.primary
		}
		// The cards the visitor may not write are pinned: a rebalance window
		// stops at them and a gather leaves them where they stand, so an
		// ordinary move is not refused for a neighbour in another repository.
		// And the ones the board's access policy does not let them edit,
		// decided on the board in hand like the domain.
		p := whole.Access
		if p.Admin(r.login) {
			p = nil
		}
		var ix *board.Index
		mayEdit := func(c board.Card) bool {
			if !r.canWrite(domainOf(c)) {
				return false
			}
			if p == nil {
				return true
			}
			if ix == nil {
				ix = board.NewIndex(whole)
			}
			return p.CanCard(r.login, ix, c, board.VerbEdit)
		}
		pinned := map[string]bool{}
		for _, c := range whole.Cards {
			if !mayEdit(c) {
				pinned[c.ItemID] = true
			}
		}
		whole.Pinned = pinned
		changes, err := plan(whole)
		if err != nil {
			return nil, err
		}
		for _, ch := range changes {
			c, ok := board.Find(whole, ch.ID)
			if !ok {
				continue
			}
			if !mayEdit(c) {
				return nil, boardservice.ErrForbidden
			}
		}
		return changes, nil
	})
}

func (v *visibleBackend) AddNote(ctx context.Context, bd board.Board, card board.Card, text string) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.AddNote(ctx, bd, card, text)
}

func (v *visibleBackend) AppendEvent(ctx context.Context, bd board.Board, card board.Card, e board.Event) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.AppendEvent(ctx, bd, card, e)
}

func (v *visibleBackend) EditNote(ctx context.Context, bd board.Board, card board.Card, note board.Note, text string) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.EditNote(ctx, bd, card, note, text)
}

func (v *visibleBackend) DeleteNote(ctx context.Context, bd board.Board, card board.Card, note board.Note) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.DeleteNote(ctx, bd, card, note)
}

func (v *visibleBackend) SetDescription(ctx context.Context, bd board.Board, card board.Card, description string) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.SetDescription(ctx, bd, card, description)
}

func (v *visibleBackend) RenameCard(ctx context.Context, bd board.Board, card board.Card, title string) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.RenameCard(ctx, bd, card, title)
}

func (v *visibleBackend) SetStage(ctx context.Context, bd board.Board, card board.Card, stage board.StageKey) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.SetStage(ctx, bd, card, stage)
}

func (v *visibleBackend) SetProgress(ctx context.Context, bd board.Board, card board.Card, progress int) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.SetProgress(ctx, bd, card, progress)
}

func (v *visibleBackend) SetZone(ctx context.Context, bd board.Board, card board.Card, zone board.ZoneKey) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.SetZone(ctx, bd, card, zone)
}

func (v *visibleBackend) SetDay(ctx context.Context, bd board.Board, card board.Card, day string) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.SetDay(ctx, bd, card, day)
}

func (v *visibleBackend) SetStart(ctx context.Context, bd board.Board, card board.Card, date string) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.SetStart(ctx, bd, card, date)
}

func (v *visibleBackend) SetSprintStart(ctx context.Context, bd board.Board, card board.Card, date string) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.SetSprintStart(ctx, bd, card, date)
}

func (v *visibleBackend) SetTeam(ctx context.Context, bd board.Board, card board.Card, team string) error {
	if err := v.writeMove(ctx, bd, card, func(c *board.Card) { c.Team = team }); err != nil {
		return err
	}
	return v.Backend.SetTeam(ctx, bd, card, team)
}

func (v *visibleBackend) SetRecurrence(ctx context.Context, bd board.Board, card board.Card, cycle string) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.SetRecurrence(ctx, bd, card, cycle)
}

func (v *visibleBackend) SetAssignee(ctx context.Context, bd board.Board, card board.Card, login string) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.SetAssignee(ctx, bd, card, login)
}

func (v *visibleBackend) SetParent(ctx context.Context, bd board.Board, card board.Card, parent string) error {
	if err := v.writeMove(ctx, bd, card, func(c *board.Card) { c.Parent = parent }); err != nil {
		return err
	}
	return v.Backend.SetParent(ctx, bd, card, parent)
}

func (v *visibleBackend) SetReviewOf(ctx context.Context, bd board.Board, card board.Card, reviewOf string) error {
	if err := v.writeMove(ctx, bd, card, func(c *board.Card) { c.ReviewOf = reviewOf }); err != nil {
		return err
	}
	return v.Backend.SetReviewOf(ctx, bd, card, reviewOf)
}

func (v *visibleBackend) SetReviewRound(ctx context.Context, bd board.Board, card board.Card, round int) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.SetReviewRound(ctx, bd, card, round)
}

// SetSprintState writes a team's pointer in the team's domain; a team not
// yet declared is declared in the primary.
func (v *visibleBackend) SetSprintState(ctx context.Context, bd board.Board, team, current, previous string) error {
	if r := rightsFrom(ctx); r != nil {
		whole, err := v.full(ctx, bd)
		if err != nil {
			return err
		}
		d, ok := board.Resolver(whole, v.primary).TeamDomain(team)
		if !ok {
			// A new team: declared where the caller chose, default the primary.
			if d, err = v.chosen(ctx, ""); err != nil {
				return err
			}
		}
		if !r.canWrite(d) {
			return boardservice.ErrForbidden
		}
		if err := v.teamEdit(ctx, bd, team); err != nil {
			return err
		}
	}
	return v.Backend.SetSprintState(ctx, bd, team, current, previous)
}

// SetSize writes the card's own file, so it needs the card's domain like
// every other field of a card. It was missed when the size landed, and the
// omission was not cosmetic: a size is what a board sums into a person's
// load and a week's plan, so a visitor who could only READ a repository
// could move numbers on every board that shows it.
func (v *visibleBackend) SetSize(ctx context.Context, bd board.Board, card board.Card, size board.SizeKey) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.SetSize(ctx, bd, card, size)
}

// SetBacklog and SetDoneAt are wrapped like every other write door. Left
// served straight from the embedded backend they were a hole: a read-only
// visitor could park a card in a domain they cannot write (hiding its work
// from the day boards), and SetDoneAt was a latent one shielded only by a
// caller's order. Both write the card's own domain, so both take the card's
// write check.
func (v *visibleBackend) SetBacklog(ctx context.Context, bd board.Board, card board.Card, parked bool) error {
	// Parking moves a task between the Team view and the Backlog: the
	// policy must let the visitor edit it on both sides.
	if err := v.writeDomain(ctx, bd, card); err != nil {
		return err
	}
	if err := v.editable(ctx, bd, card, func(c *board.Card) { c.Parked = parked }); err != nil {
		return err
	}
	return v.Backend.SetBacklog(ctx, bd, card, parked)
}

func (v *visibleBackend) SetDoneAt(ctx context.Context, bd board.Board, card board.Card, day string) error {
	if err := v.write(ctx, bd, card); err != nil {
		return err
	}
	return v.Backend.SetDoneAt(ctx, bd, card, day)
}

// SetPersonCapacity writes users/<login>.yaml, which lives in the PRIMARY
// domain: people are the board's, not a domain's. So the right it needs is
// the right to write the primary, whatever else the visitor can read.
func (v *visibleBackend) SetPersonCapacity(ctx context.Context, bd board.Board, login string, points int) error {
	if r := rightsFrom(ctx); r != nil && !r.canWrite(v.primary) {
		return boardservice.ErrForbidden
	}
	if err := v.adminOnly(ctx, bd); err != nil {
		return err
	}
	return v.Backend.SetPersonCapacity(ctx, bd, login, points)
}

// SetTeamPoints writes the team's own file, in the team's domain — the same
// file and the same right as its sprint pointer.
func (v *visibleBackend) SetTeamPoints(ctx context.Context, bd board.Board, team string, points int) error {
	if r := rightsFrom(ctx); r != nil {
		whole, err := v.full(ctx, bd)
		if err != nil {
			return err
		}
		d, ok := board.Resolver(whole, v.primary).TeamDomain(team)
		if !ok {
			if d, err = v.chosen(ctx, ""); err != nil {
				return err
			}
		}
		if !r.canWrite(d) {
			return boardservice.ErrForbidden
		}
		if err := v.teamEdit(ctx, bd, team); err != nil {
			return err
		}
	}
	return v.Backend.SetTeamPoints(ctx, bd, team, points)
}

// CheckWrite answers the write check for a card before anything is written
// (boardservice.WriteChecker): a gesture writing many cards asks it of every
// one first, and is refused whole rather than half-way.
func (v *visibleBackend) CheckWrite(ctx context.Context, bd board.Board, card board.Card) error {
	return v.write(ctx, bd, card)
}
