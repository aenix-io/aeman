package board

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"
)

// AC1–AC12 — access control (docs/design/access.md, ADR 0005). A board with
// no policy is open: everyone the forge lets read sees everything and edits
// what the forge lets them write. A board with a policy denies by default:
// an admin may do everything, a team's members what their role's rules
// grant, everyone signed in may view a public team's cards, nobody else
// anything. Rules only ever add.

func accessBoard(p *Policy) Board {
	b := NewBoard([]Card{
		{ItemID: "_", Title: SprintStateTitle, Team: ""},
		{ItemID: "T_PORTAL", Title: SprintStateTitle, Team: "portal", SprintStart: "2026-08-24"},
		{ItemID: "T_OPS", Title: SprintStateTitle, Team: "ops", SprintStart: "2026-08-24"},
		{ItemID: "GOAL", Title: "goal", Type: TypeGoal, Team: "portal"},
		{ItemID: "EPIC", Title: "epic", Type: TypeEpic, Parent: "GOAL"},
		{ItemID: "UNDER", Title: "task under the epic", Parent: "EPIC", Day: "2026-08-26"},
		{ItemID: "WORK", Title: "loose task in work", Team: "portal", Day: "2026-08-26"},
		{ItemID: "PARKED", Title: "loose task parked", Team: "portal", Parked: true},
		{ItemID: "OPS", Title: "ops task", Team: "ops", Day: "2026-08-26"},
		{ItemID: "NOTEAM", Title: "nobody's task", Day: "2026-08-26"},
		{ItemID: "REVIEW", Title: "review of UNDER", ReviewOf: "UNDER", Day: "2026-08-26"},
	})
	b.Access = p
	return b
}

func card(t *testing.T, b Board, id string) Card {
	t.Helper()
	c, ok := Find(b, id)
	if !ok {
		t.Fatalf("no card %s", id)
	}
	return c
}

// AC1 — what a card IS, for access: a planning card is Strategy; a task is
// Team while in work and Backlog while parked; a task under a planning card
// is Strategy as well, at any depth, and so is the review of such a task.
func TestCardResources(t *testing.T) {
	b := accessBoard(nil)
	ix := NewIndex(b)
	cases := map[string][]Resource{
		"GOAL":   {ResourceStrategy},
		"EPIC":   {ResourceStrategy},
		"UNDER":  {ResourceTeam, ResourceStrategy},
		"WORK":   {ResourceTeam},
		"PARKED": {ResourceBacklog},
		"REVIEW": {ResourceTeam, ResourceStrategy},
	}
	for id, want := range cases {
		if got := CardResources(ix, card(t, b, id)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: resources %v, want %v", id, got, want)
		}
	}
}

// AC2 — no policy is today's board: every verb on every card, every login,
// every team visible, everybody may sign in.
func TestNoPolicyIsOpen(t *testing.T) {
	var p *Policy
	b := accessBoard(p)
	ix := NewIndex(b)
	for _, c := range b.Cards {
		for _, v := range []Verb{VerbView, VerbEdit} {
			if !p.CanCard("anyone", ix, c, v) {
				t.Fatalf("no policy refused %s %s", v, c.ItemID)
			}
		}
	}
	if !p.MaySignIn("anyone") || !p.TeamVisible("anyone", "ops") || p.Enabled() {
		t.Fatal("no policy must admit everyone, show every team and read as disabled")
	}
}

func portalPolicy() *Policy {
	return &Policy{
		Admins: []string{"root"},
		Roles: []Role{{Name: "planner", Rules: []Rule{
			{Resources: []Resource{ResourceStrategy}, Verbs: []Verb{VerbEdit}},
			{Resources: []Resource{ResourceBacklog}, Verbs: []Verb{VerbView}},
		}}},
		Teams: map[string]TeamAccess{
			"portal": {Visibility: VisibilityPublic, Members: []Binding{
				{Login: "ed", Role: RoleEditor}, {Login: "vi", Role: RoleViewer}, {Login: "pl", Role: "planner"},
				{Login: "ghost", Role: "no-such-role"},
			}},
			"ops": {Visibility: VisibilityPrivate, Members: []Binding{{Login: "op", Role: RoleEditor}}},
		},
	}
}

// AC3 — deny by default, rules add: the decision for each kind of visitor on
// each kind of card. A public team is viewable by everyone signed in and
// editable by nobody but its editors; a private team is not there at all
// for a non-member; a role naming nothing the board defines grants nothing;
// edit implies view; an admin may everything.
func TestPolicyDecisions(t *testing.T) {
	b := accessBoard(portalPolicy())
	ix := NewIndex(b)
	type want struct{ view, edit bool }
	cases := []struct {
		login, card string
		want        want
	}{
		{"root", "OPS", want{true, true}},
		{"root", "NOTEAM", want{true, true}},
		{"ed", "WORK", want{true, true}},
		{"ed", "PARKED", want{true, true}},
		{"ed", "GOAL", want{true, true}},
		{"ed", "OPS", want{false, false}},
		{"vi", "WORK", want{true, false}},
		{"vi", "GOAL", want{true, false}},
		// planner: edit on strategy (and so view), view on backlog; public
		// adds view of everything in the team.
		{"pl", "GOAL", want{true, true}},
		{"pl", "UNDER", want{true, true}}, // a descendant of a strategy card
		{"pl", "REVIEW", want{true, true}},
		{"pl", "WORK", want{true, false}},
		{"pl", "PARKED", want{true, false}},
		// Bound to a role nobody defined: only what public gives.
		{"ghost", "WORK", want{true, false}},
		// Not a member: public portal is viewable, private ops is not.
		{"stranger", "WORK", want{true, false}},
		{"stranger", "OPS", want{false, false}},
		{"op", "OPS", want{true, true}},
		{"op", "WORK", want{true, false}},
		// The no-team group has no access entry: public, nobody bound.
		{"ed", "NOTEAM", want{true, false}},
	}
	p := b.Access
	for _, tc := range cases {
		c := card(t, b, tc.card)
		got := want{p.CanCard(tc.login, ix, c, VerbView), p.CanCard(tc.login, ix, c, VerbEdit)}
		if got != tc.want {
			t.Errorf("%s on %s: view=%v edit=%v, want view=%v edit=%v", tc.login, tc.card, got.view, got.edit, tc.want.view, tc.want.edit)
		}
	}
}

// AC4 — a team's roster entry (its sprint-state card) is seen by whoever may
// view something of the team, and edited — renamed, reordered, removed —
// by an admin only. Its sprint pointer is moved by the team's editors
// through the sprint door, not through the entry.
func TestRosterEntriesAreTheAdmins(t *testing.T) {
	p := portalPolicy()
	b := accessBoard(p)
	ix := NewIndex(b)
	ops := Card{ItemID: "T_OPS", Title: SprintStateTitle, Team: "ops"}
	if p.CanCard("op", ix, ops, VerbEdit) || !p.CanCard("op", ix, ops, VerbView) {
		t.Fatal("a member views the team's entry and does not edit it")
	}
	if p.CanCard("stranger", ix, ops, VerbView) {
		t.Fatal("a private team's entry is not shown to a stranger")
	}
	if !p.CanCard("root", ix, ops, VerbEdit) {
		t.Fatal("an admin edits a team's entry")
	}
	if !p.CanTeam("op", "ops", ResourceTeam, VerbEdit) || p.CanTeam("vi", "portal", ResourceTeam, VerbEdit) {
		t.Fatal("the sprint door: a team editor may, a viewer may not")
	}
}

// AC5 — who may sign in: nobody listed means everyone the forge lets in; a
// list (even an empty one) means its logins, the admins and every team's
// members — a binding is a grant nobody would make to someone shut out.
func TestMaySignIn(t *testing.T) {
	p := portalPolicy()
	if !p.MaySignIn("stranger") {
		t.Fatal("no allowlist: everyone signs in")
	}
	p.SignInRestricted = true
	p.SignIn = []string{"listed"}
	for _, l := range []string{"listed", "root", "ed", "op"} {
		if !p.MaySignIn(l) {
			t.Errorf("%s refused", l)
		}
	}
	if p.MaySignIn("stranger") || p.MaySignIn("") {
		t.Fatal("an unlisted login signed in")
	}
	p.SignIn = nil
	if p.MaySignIn("listed") || !p.MaySignIn("root") {
		t.Fatal("an empty allowlist admits admins and members only")
	}
}

// AC6 — a team's visibility for a visitor: some view on any resource.
func TestTeamVisible(t *testing.T) {
	p := portalPolicy()
	if !p.TeamVisible("stranger", "portal") || p.TeamVisible("stranger", "ops") || !p.TeamVisible("op", "ops") || !p.TeamVisible("root", "ops") {
		t.Fatal("public for everyone, private for members and admins")
	}
	// A team the policy does not mention is public.
	if !p.TeamVisible("stranger", "newteam") {
		t.Fatal("a team with no entry is public")
	}
}

// AC7 — the rules are validated on the way in: a visibility, a resource or
// a verb the model does not have, a role redefining a built-in, a binding to
// an undefined role, an empty or duplicated login.
func TestPolicyValidate(t *testing.T) {
	if err := portalPolicy().Validate(); err == nil {
		t.Fatal("a binding to an undefined role must be refused on write")
	}
	ok := portalPolicy()
	m := ok.Teams["portal"]
	m.Members = m.Members[:3]
	ok.Teams["portal"] = m
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid policy refused: %v", err)
	}
	bad := []func(p *Policy){
		func(p *Policy) { p.Teams["ops"] = TeamAccess{Visibility: "secret"} },
		func(p *Policy) { p.Roles[0].Rules[0].Verbs = []Verb{"delete"} },
		func(p *Policy) { p.Roles[0].Rules[0].Resources = []Resource{"cards"} },
		func(p *Policy) { p.Roles = append(p.Roles, Role{Name: RoleEditor}) },
		func(p *Policy) { p.Roles = append(p.Roles, Role{Name: ""}) },
		func(p *Policy) { p.Admins = append(p.Admins, "") },
		func(p *Policy) {
			p.Teams["ops"] = TeamAccess{Members: []Binding{{Login: "a", Role: RoleViewer}, {Login: "a", Role: RoleEditor}}}
		},
	}
	for i, f := range bad {
		p := portalPolicy()
		m := p.Teams["portal"]
		m.Members = m.Members[:3]
		p.Teams["portal"] = m
		f(p)
		if err := p.Validate(); err == nil {
			t.Errorf("bad policy %d accepted", i)
		}
	}
}

// AC8 — "*" names every resource or every verb, as in a Kubernetes rule.
func TestWildcardRules(t *testing.T) {
	p := &Policy{
		Roles: []Role{{Name: "all", Rules: []Rule{{Resources: []Resource{ResourceAll}, Verbs: []Verb{VerbAll}}}}},
		Teams: map[string]TeamAccess{"ops": {Visibility: VisibilityPrivate, Members: []Binding{{Login: "w", Role: "all"}}}},
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, r := range AllResources {
		if !p.CanTeam("w", "ops", r, VerbEdit) {
			t.Fatalf("wildcard did not grant edit on %s", r)
		}
	}
}

// AC9 — the projection: a visitor's board holds the cards they may view and
// the teams they may see; with no policy it is exactly Visible's.
func TestVisibleToNarrowsByPolicy(t *testing.T) {
	all := func(string) bool { return true }
	open := accessBoard(nil)
	if got := VisibleTo(open, "", all, "stranger"); !reflect.DeepEqual(cardIDs(got.Cards), cardIDs(Visible(open, "", all).Cards)) {
		t.Fatal("no policy: VisibleTo must be Visible")
	}
	b := accessBoard(portalPolicy())
	got := VisibleTo(b, "", all, "stranger")
	if slices.Contains(cardIDs(got.Cards), "OPS") {
		t.Fatal("a private team's card reached a stranger")
	}
	if !slices.Contains(cardIDs(got.Cards), "WORK") || !slices.Contains(cardIDs(got.Cards), "NOTEAM") {
		t.Fatal("public cards are the stranger's to see")
	}
	if _, ok := got.SprintStates["ops"]; ok || slices.Contains(got.TeamOrder, "ops") {
		t.Fatal("a private team's roster entry reached a stranger")
	}
	if got.Access != b.Access {
		t.Fatal("the projection keeps the policy, so writes can be decided off it")
	}
	if member := VisibleTo(b, "", all, "op"); !slices.Contains(cardIDs(member.Cards), "OPS") {
		t.Fatal("a member sees the private team")
	}
}

// AC10 — the case table the frontend mirror runs too (web/src/access.ts):
// what a review's grants allow on a card, decided from the card's place.
func TestAccessCaseTable(t *testing.T) {
	data, err := os.ReadFile("testdata/access_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name  string `json:"name"`
		Cards []Card `json:"cards"`
		Admin bool   `json:"admin"`
		// Grants: team → resource → verbs.
		Grants map[string]map[Resource][]Verb `json:"grants"`
		Expect map[string]struct {
			View bool `json:"view"`
			Edit bool `json:"edit"`
		} `json:"expect"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		b := NewBoard(tc.Cards)
		ix := NewIndex(b)
		grants := func(team string) Grant {
			if tc.Admin {
				return FullGrant()
			}
			g := Grant{}
			for r, vs := range tc.Grants[team] {
				for _, v := range vs {
					g.add(r, v)
				}
			}
			return g
		}
		for id, want := range tc.Expect {
			c := card(t, b, id)
			if got := CardAllowed(grants, ix, c, VerbView); got != want.View {
				t.Errorf("%s: view %s = %v, want %v", tc.Name, id, got, want.View)
			}
			if got := CardAllowed(grants, ix, c, VerbEdit); got != want.Edit {
				t.Errorf("%s: edit %s = %v, want %v", tc.Name, id, got, want.Edit)
			}
		}
	}
}

// AC12 — a team's entry follows a rename (the cache renames in place; the
// file is stored by id and needs nothing), and the original policy, shared
// by projections already handed out, is left as it was.
func TestRenameTeamKeepsTheEntry(t *testing.T) {
	p := portalPolicy()
	q := p.RenameTeam("ops", "platform")
	if !q.Teams["platform"].Private() || q.TeamVisible("stranger", "platform") {
		t.Fatal("the renamed private team lost its entry")
	}
	if _, still := q.Teams["ops"]; still {
		t.Fatal("the old name kept an entry")
	}
	if _, ok := p.Teams["ops"]; !ok {
		t.Fatal("the shared policy was modified")
	}
	var none *Policy
	if none.RenameTeam("a", "b") != nil {
		t.Fatal("no policy stays none")
	}
}
