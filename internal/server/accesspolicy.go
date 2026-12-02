package server

import (
	"context"
	"encoding/json"

	"github.com/aenix-io/aeman/internal/server/apiv1"
	"github.com/aenix-io/aeman/pkg/apiserver"
	"github.com/aenix-io/aeman/pkg/board"
	"github.com/aenix-io/aeman/pkg/boardservice"
)

// The board's access policy, enforced (docs/design/access.md, ADR 0005).
// The forge's per-repository rights stay the outer gate (access.go,
// visible.go); the policy narrows within them, decided off the cached
// board's policy for the visitor's login. Every door passes here: REST and
// MCP through the visible backend, the watch through the subscription's
// predicates below.

// signInGate refuses a visitor the board's allowlist does not admit. No
// board, no policy, no rights: nothing to refuse.
func (s *Server) signInGate(ctx context.Context, rights *domainRights) error {
	if s.gitBE == nil || rights == nil {
		return nil
	}
	p, err := s.gitBE.policy(ctx, s.boardRef())
	if err != nil {
		// The board could not be read: the handler behind will say so in
		// its own terms.
		return nil //nolint:nilerr // the gate decides nothing it cannot read
	}
	if !p.MaySignIn(rights.login) {
		return boardservice.ErrSignInRefused
	}
	return nil
}

// policy is the cached board's access policy, loading the board once if it
// has never been read. A stale cache answers too: the gate in front of every
// request must not wait for a reload.
func (b *storeBackend) policy(ctx context.Context, boardID string) (*board.Policy, error) {
	e := b.store.entry(storeKey(boardID))
	e.mu.Lock()
	if e.loaded || !e.loadedAt.IsZero() {
		p := e.board.Access
		e.mu.Unlock()
		return p, nil
	}
	e.mu.Unlock()
	bd, err := b.LoadBoard(ctx, boardID)
	if err != nil {
		return nil, err
	}
	return bd.Access, nil
}

// seer is the card predicate the rights give on a board: the card's domain
// readable, and the policy letting the login view it — decided on ix, the
// WHOLE board's index, where the card's team and place are known.
func (r *domainRights) seer(p *board.Policy, ix *board.Index) func(board.Card) bool {
	return r.cardSeer(p, func() *board.Index { return ix })
}

// cardSeer is seer with the index built only if the policy needs it.
func (r *domainRights) cardSeer(p *board.Policy, index func() *board.Index) func(board.Card) bool {
	if r == nil {
		return func(board.Card) bool { return true }
	}
	if p == nil || p.Admin(r.login) {
		return func(c board.Card) bool { return r.canRead(c.Domain) }
	}
	return func(c board.Card) bool {
		return r.canRead(c.Domain) && p.CanCard(r.login, index(), c, board.VerbView)
	}
}

// cardSeer is the subscription's predicate.
func (sub *subscription) cardSeer(p *board.Policy, index func() *board.Index) func(board.Card) bool {
	return sub.rights.cardSeer(p, index)
}

// seesTeam reports a team the visitor may see at all under the policy.
func (r *domainRights) seesTeam(p *board.Policy, team string) bool {
	return r == nil || p.TeamVisible(r.login, team)
}

// resyncAll ends every watch of the board with a 410: the policy changed,
// and what each visitor may see changed with it in ways no frame expresses.
// Each client re-lists under the new rules (G85's recovery). The caller
// holds e.mu.
func (e *boardEntry) resyncAll() {
	for sub := range e.watchers {
		if sub.overflowed.CompareAndSwap(false, true) {
			close(sub.gone)
		}
	}
}

// samePolicy reports two policies that decide alike — the same pointer, or
// both none. A reload builds a fresh policy every time, so the comparison is
// by content.
func samePolicy(a, b *board.Policy) bool {
	if a == nil || b == nil {
		return a == b
	}
	return policyKey(a) == policyKey(b)
}

// policyKey is a policy's content, for comparing two reads of it (the
// encoder sorts the teams).
func policyKey(p *board.Policy) string {
	data, err := json.Marshal(p)
	if err != nil {
		return ""
	}
	return string(data)
}

// ---- the cache: writing the policy ----

func (b *storeBackend) accessBackend() (boardservice.AccessBackend, error) {
	ab, ok := b.inner.(boardservice.AccessBackend)
	if !ok {
		return nil, boardservice.ErrAccessUnsupported
	}
	return ab, nil
}

// SetAccess writes the policy at once (it is roster, not queued card work),
// installs it in the cache and ends every watch so each re-lists under it.
func (b *storeBackend) SetAccess(ctx context.Context, bd board.Board, p *board.Policy) error {
	ab, err := b.accessBackend()
	if err != nil {
		return err
	}
	if err := ab.SetAccess(ctx, bd, p); err != nil {
		return err
	}
	fresh, err := b.inner.LoadBoard(ctx, bd.Board)
	if err != nil {
		return err
	}
	e := b.store.entry(storeKey(bd.Board))
	e.mu.Lock()
	if e.loaded {
		e.board.Access = fresh.Access
		e.resyncAll()
	}
	e.mu.Unlock()
	return nil
}

// ---- the visitor's rights ----

// policy is the policy a write is decided against: the one the visitor's
// board was projected with, else the cache's.
func (v *visibleBackend) policy(ctx context.Context, bd board.Board) (*board.Policy, error) {
	if bd.Access != nil {
		return bd.Access, nil
	}
	if sb, ok := v.Backend.(*storeBackend); ok {
		return sb.policy(ctx, bd.Board)
	}
	whole, err := v.Backend.LoadBoard(ctx, bd.Board)
	if err != nil {
		return nil, err
	}
	return whole.Access, nil
}

// restricted is the policy a visitor's write must pass, nil when none
// applies: no rights (the server's own callers), no policy, or an admin.
func (v *visibleBackend) restricted(ctx context.Context, bd board.Board) (*board.Policy, string, error) {
	r := rightsFrom(ctx)
	if r == nil {
		return nil, "", nil
	}
	p, err := v.policy(ctx, bd)
	if err != nil || p == nil || p.Admin(r.login) {
		return nil, r.login, err
	}
	return p, r.login, nil
}

// editable checks the policy lets the visitor edit the card as it stands
// and, when change is given, as it will stand after it — a move between
// teams, into or out of the backlog, under or out of a plan needs edit on
// both sides.
func (v *visibleBackend) editable(ctx context.Context, bd board.Board, c board.Card, change func(*board.Card)) error {
	p, login, err := v.restricted(ctx, bd)
	if err != nil || p == nil {
		return err
	}
	whole, err := v.full(ctx, bd)
	if err != nil {
		return err
	}
	if cur, ok := board.Find(whole, c.ItemID); ok {
		c = cur
	}
	ix := board.NewIndex(whole)
	if !p.CanCard(login, ix, c, board.VerbEdit) {
		return boardservice.ErrForbidden
	}
	if change == nil {
		return nil
	}
	after := c
	change(&after)
	return v.editableAs(p, login, whole, after)
}

// editableAs decides edit on a card placed in the whole board as given —
// a card about to be created or moved.
func (v *visibleBackend) editableAs(p *board.Policy, login string, whole board.Board, c board.Card) error {
	cards := make([]board.Card, 0, len(whole.Cards)+1)
	placed := false
	for _, k := range whole.Cards {
		if k.ItemID == c.ItemID && c.ItemID != "" {
			k, placed = c, true
		}
		cards = append(cards, k)
	}
	if !placed {
		cards = append(cards, c)
	}
	probe := whole
	probe.Cards = cards
	if !p.CanCard(login, board.NewIndex(probe), c, board.VerbEdit) {
		return boardservice.ErrForbidden
	}
	return nil
}

// adminOnly is the board's roster under a policy: teams, customers and
// people's capacities are the admins'.
func (v *visibleBackend) adminOnly(ctx context.Context, bd board.Board) error {
	p, _, err := v.restricted(ctx, bd)
	if err != nil {
		return err
	}
	if p != nil {
		return boardservice.ErrForbidden
	}
	return nil
}

// teamEdit is the sprint door: a team's pointer and capacity are edited by
// whoever may edit its Team view; a team the board does not declare yet is
// the roster's, so the admins'.
func (v *visibleBackend) teamEdit(ctx context.Context, bd board.Board, team string) error {
	p, login, err := v.restricted(ctx, bd)
	if err != nil || p == nil {
		return err
	}
	whole, err := v.full(ctx, bd)
	if err != nil {
		return err
	}
	if _, declared := whole.SprintStates[team]; !declared && team != "" {
		return boardservice.ErrForbidden
	}
	if !p.CanTeam(login, team, board.ResourceTeam, board.VerbEdit) {
		return boardservice.ErrForbidden
	}
	return nil
}

// SetAccess is the policy's own write: the primary's write right (the
// files live there), and — once a policy is on — an admin's.
func (v *visibleBackend) SetAccess(ctx context.Context, bd board.Board, p *board.Policy) error {
	ab, ok := v.Backend.(boardservice.AccessBackend)
	if !ok {
		return boardservice.ErrAccessUnsupported
	}
	if err := v.mayManage(ctx, bd); err != nil {
		return err
	}
	return ab.SetAccess(ctx, bd, p)
}

// mayManage is the right to read and write the policy whole.
func (v *visibleBackend) mayManage(ctx context.Context, bd board.Board) error {
	r := rightsFrom(ctx)
	if r == nil {
		return nil
	}
	if !r.canWrite(v.primary) {
		return boardservice.ErrForbidden
	}
	cur, err := v.policy(ctx, bd)
	if err != nil {
		return err
	}
	if cur != nil && !cur.Admin(r.login) {
		return boardservice.ErrForbidden
	}
	return nil
}

// ---- the routes (ADR 0002: what the admin screen does, an agent may) ----

// GetAccess serves the whole policy to whoever may manage it.
func (a surface) GetAccess(ctx context.Context, _ apiv1.GetAccessRequestObject) (apiv1.GetAccessResponseObject, error) {
	pol, err := a.accessPolicy(staleOK(ctx))
	if err != nil {
		return nil, err
	}
	return apiv1.GetAccess200JSONResponse(pol), nil
}

// SetAccess replaces the policy and answers it as it now stands.
func (a surface) SetAccess(ctx context.Context, req apiv1.SetAccessRequestObject) (apiv1.SetAccessResponseObject, error) {
	svc, boardID, err := a.s.serviceOf()
	if err != nil {
		return nil, err
	}
	if err := svc.SetAccess(staleOK(ctx), boardID, req.Body.Policy()); err != nil {
		return nil, err
	}
	pol, err := a.accessPolicy(staleOK(ctx))
	if err != nil {
		return nil, err
	}
	return apiv1.SetAccess200JSONResponse(pol), nil
}

// accessPolicy is the policy as a resource, for a caller who may manage it.
func (a surface) accessPolicy(ctx context.Context) (apiserver.AccessPolicy, error) {
	svc, boardID, err := a.s.serviceOf()
	if err != nil {
		return apiserver.AccessPolicy{}, err
	}
	if err := svc.MayManageAccess(ctx, boardID); err != nil {
		return apiserver.AccessPolicy{}, err
	}
	// Whoever may manage it sees every team: an admin's board is whole,
	// and with no policy nothing narrows it beyond the repositories.
	bd, err := svc.Board(ctx, boardID)
	if err != nil {
		return apiserver.AccessPolicy{}, err
	}
	return apiserver.AccessPolicyOf(bd.Access, apiserver.BoardTeams(bd)), nil
}

// GetAccessReview answers what the caller may do, per team their board shows.
func (a surface) GetAccessReview(ctx context.Context, _ apiv1.GetAccessReviewRequestObject) (apiv1.GetAccessReviewResponseObject, error) {
	ctx = staleOK(ctx)
	svc, boardID, err := a.s.serviceOf()
	if err != nil {
		return nil, err
	}
	bd, err := svc.Board(ctx, boardID)
	if err != nil {
		return nil, err
	}
	login := board.ActorFrom(ctx)
	if r := rightsFrom(ctx); r != nil {
		login = r.login
	}
	manage := svc.MayManageAccess(ctx, boardID) == nil
	return apiv1.GetAccessReview200JSONResponse(apiserver.AccessReviewOf(bd.Access, login, manage, apiserver.BoardTeams(bd))), nil
}

// MayManageAccess is boardservice.AccessManager.
func (v *visibleBackend) MayManageAccess(ctx context.Context, bd board.Board) error {
	return v.mayManage(ctx, bd)
}
