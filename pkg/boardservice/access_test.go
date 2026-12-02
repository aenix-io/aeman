package boardservice_test

import (
	"context"
	"errors"
	"testing"

	"github.com/aenix-io/aeman/pkg/board"
	"github.com/aenix-io/aeman/pkg/boardservice"
	"github.com/aenix-io/aeman/pkg/boardservice/boardservicetest"
)

// AC11 — the access policy is written through the service (ADR 0002: every
// rule where every door passes). The service validates it, names each team
// entry by the team's roster id so a rename keeps it, and refuses a policy
// that would leave the person writing it unable to manage it.

func accessFake() *boardservicetest.Backend {
	return boardservicetest.New(nil, map[string]board.SprintState{
		"portal": {ItemID: "01JB4TEAM", Current: "2026-08-24"},
		"":       {ItemID: "_"},
	})
}

func TestSetAccessNamesTeamsByTheirRosterID(t *testing.T) {
	fake := accessFake()
	svc := boardservice.New(fake)
	ctx := board.WithActor(context.Background(), "root")
	p := &board.Policy{Admins: []string{"root"}, Teams: map[string]board.TeamAccess{
		"portal": {Visibility: board.VisibilityPrivate, Members: []board.Binding{{Login: "ed", Role: board.RoleEditor}}},
		"":       {Members: []board.Binding{{Login: "vi", Role: board.RoleViewer}}},
	}}
	if err := svc.SetAccess(ctx, "acme", p); err != nil {
		t.Fatal(err)
	}
	if !fake.Saw("SetAccess =_,portal=01JB4TEAM") {
		t.Fatal("the team entries were not stored under their roster ids")
	}
	got, err := svc.Access(ctx, "acme")
	if err != nil || got == nil || !got.Teams["portal"].Private() {
		t.Fatalf("read back %+v %v", got, err)
	}
}

func TestSetAccessRefusesWhatTheModelCannotHold(t *testing.T) {
	svc := boardservice.New(accessFake())
	ctx := board.WithActor(context.Background(), "root")
	cases := map[string]struct {
		p    *board.Policy
		want error
	}{
		"unknown team": {&board.Policy{Admins: []string{"root"}, Teams: map[string]board.TeamAccess{"ghosts": {}}}, boardservice.ErrTeamNotFound},
		"bad role":     {&board.Policy{Admins: []string{"root"}, Teams: map[string]board.TeamAccess{"portal": {Members: []board.Binding{{Login: "a", Role: "boss"}}}}}, board.ErrInvalidPolicy},
		// Turning the policy on, or keeping it, without yourself among the
		// admins would leave nobody you know of able to change it back.
		"lockout": {&board.Policy{Admins: []string{"someone-else"}}, boardservice.ErrAccessLockout},
	}
	for name, tc := range cases {
		if err := svc.SetAccess(ctx, "acme", tc.p); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.want)
		}
	}
	// Turning it off is never a lockout: the board is open again.
	if err := svc.SetAccess(ctx, "acme", nil); err != nil {
		t.Fatalf("turning the policy off: %v", err)
	}
}

// A board whose storage keeps no policy says so rather than pretending.
func TestSetAccessUnsupported(t *testing.T) {
	type plain struct{ boardservice.Backend }
	svc := boardservice.New(plain{accessFake()})
	err := svc.SetAccess(board.WithActor(context.Background(), "root"), "acme", &board.Policy{Admins: []string{"root"}})
	if !errors.Is(err, boardservice.ErrAccessUnsupported) {
		t.Fatalf("err = %v", err)
	}
}
