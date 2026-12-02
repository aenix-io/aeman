package apiserver

import (
	"reflect"
	"testing"

	"github.com/aenix-io/aeman/pkg/board"
)

// The access resources (docs/design/access.md): the policy round-trips
// through its wire shape; the built-in roles are shown and never written; a
// team entry that says nothing is no entry; the review with no policy grants
// everything on every team.

func TestAccessPolicyWireRoundTrip(t *testing.T) {
	p := &board.Policy{
		SignInRestricted: true, SignIn: []string{"listed"}, Admins: []string{"root"},
		Roles: []board.Role{{Name: "planner", Rules: []board.Rule{{Resources: []board.Resource{"strategy"}, Verbs: []board.Verb{"edit"}}}}},
		Teams: map[string]board.TeamAccess{"ops": {Visibility: board.VisibilityPrivate, Members: []board.Binding{{Login: "op", Role: "editor"}}}},
	}
	res := AccessPolicyOf(p, []string{"", "portal", "ops"})
	if len(res.Spec.Roles) != 3 || !res.Spec.Roles[0].Builtin || res.Spec.Roles[2].Builtin {
		t.Fatalf("roles = %+v", res.Spec.Roles)
	}
	if len(res.Spec.Teams) != 3 || res.Spec.Teams[1].Visibility != "public" || res.Spec.Teams[2].Visibility != "private" {
		t.Fatalf("teams = %+v", res.Spec.Teams)
	}
	back := res.Spec.Policy()
	if !reflect.DeepEqual(back.Roles, p.Roles) || !reflect.DeepEqual(back.Teams, p.Teams) || !back.SignInRestricted {
		t.Fatalf("round trip:\n%+v\nwant\n%+v", back, p)
	}
	if (AccessPolicySpec{Enabled: false}).Policy() != nil {
		t.Fatal("a disabled spec is no policy")
	}
}

func TestAccessReviewWithoutAPolicyGrantsEverything(t *testing.T) {
	rv := AccessReviewOf(nil, "anyone", true, []string{"", "portal"})
	if rv.Status.Enabled || len(rv.Status.Teams) != 2 {
		t.Fatalf("review = %+v", rv.Status)
	}
	for _, tm := range rv.Status.Teams {
		if !reflect.DeepEqual(tm.Verbs.Strategy, []string{"view", "edit"}) {
			t.Fatalf("team %q verbs %+v", tm.Team, tm.Verbs)
		}
	}
}

func TestBoardTeamsIncludesTheNoTeamGroup(t *testing.T) {
	bd := board.Board{TeamOrder: []string{"portal"}, SprintStates: map[string]board.SprintState{"portal": {}, "ops": {}}}
	if got := BoardTeams(bd); !reflect.DeepEqual(got, []string{"", "portal", "ops"}) {
		t.Fatalf("teams = %v", got)
	}
}
