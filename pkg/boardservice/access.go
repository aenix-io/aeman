package boardservice

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/aenix-io/aeman/pkg/board"
)

// Access — docs/design/access.md, rows AC1–AC21. The policy is read with the
// board (Board.Access) and written whole, as one change. Who may write it
// is the visibility layer's question (the admins, or anyone who may write
// the primary while there is no policy); what may be written is this one's.

// AccessBackend is what a backend offers to store the access policy. A
// separate interface, so an embedder's backend written before the feature
// still satisfies Backend.
type AccessBackend interface {
	// SetAccess writes the whole policy (nil: none — the board is open).
	// Every team entry carries the team's roster id.
	SetAccess(ctx context.Context, b board.Board, p *board.Policy) error
}

// AccessManager is a backend that decides who may manage the policy (the
// server's visibility layer); the service asks it before anything else.
type AccessManager interface {
	MayManageAccess(ctx context.Context, b board.Board) error
}

// ErrAccessUnsupported is a backend that keeps no access policy.
var ErrAccessUnsupported = errors.New("this board's storage keeps no access policy")

// ErrAccessLockout is a policy that does not keep the person writing it
// among the admins: nobody they know of could change it back.
var ErrAccessLockout = errors.New("keep yourself among the admins: the policy would leave you unable to change it")

// ErrSignInRefused is a login the policy's sign-in allowlist does not admit.
var ErrSignInRefused = errors.New("this board does not admit your account: ask one of its admins")

// MayManageAccess reports whether the caller may read and write the policy
// whole (nil: yes), as the backend decides; a backend that decides nothing
// lets everyone — it has no visitors.
func (s *Service) MayManageAccess(ctx context.Context, boardID string) error {
	m, ok := s.backend.(AccessManager)
	if !ok {
		return nil
	}
	b, err := s.backend.LoadBoard(ctx, boardID)
	if err != nil {
		return err
	}
	return m.MayManageAccess(ctx, b)
}

// Access is the board's access policy; nil when there is none.
func (s *Service) Access(ctx context.Context, boardID string) (*board.Policy, error) {
	b, err := s.backend.LoadBoard(ctx, boardID)
	if err != nil {
		return nil, err
	}
	return b.Access, nil
}

// SetAccess replaces the board's access policy; nil turns it off. The
// policy is validated (board.Policy.Validate), each team entry is named by
// its team's roster id — a team the board does not declare is refused —
// and a policy that leaves the actor out of the admins is refused too.
func (s *Service) SetAccess(ctx context.Context, boardID string, p *board.Policy) error {
	ab, ok := s.backend.(AccessBackend)
	if !ok {
		return ErrAccessUnsupported
	}
	b, err := s.backend.LoadBoard(ctx, boardID)
	if err != nil {
		return err
	}
	// Whether the caller may write it at all comes before what they wrote:
	// a refusal for a policy nobody let them change says nothing about it.
	if m, ok := s.backend.(AccessManager); ok {
		if err := m.MayManageAccess(ctx, b); err != nil {
			return err
		}
	}
	if p == nil {
		return ab.SetAccess(ctx, b, nil)
	}
	if err := p.Validate(); err != nil {
		return err
	}
	if actor := board.ActorFrom(ctx); !p.Admin(actor) {
		return ErrAccessLockout
	}
	out := *p
	out.Teams = make(map[string]board.TeamAccess, len(p.Teams))
	for _, name := range slices.Sorted(maps.Keys(p.Teams)) {
		ta := p.Teams[name]
		st, ok := b.SprintStates[name]
		switch {
		case ok && st.ItemID != "":
			ta.ID = st.ItemID
		case name == "":
			ta.ID = "_"
		default:
			return fmt.Errorf("%w: %q", ErrTeamNotFound, name)
		}
		out.Teams[name] = ta
	}
	return ab.SetAccess(ctx, b, &out)
}
