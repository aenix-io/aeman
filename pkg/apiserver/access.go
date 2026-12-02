package apiserver

import (
	"maps"
	"slices"

	"github.com/aenix-io/aeman/pkg/board"
)

// The access policy on the wire (docs/design/access.md): AccessPolicy is
// the whole policy, read and written by the admins; AccessReview is what
// one visitor may do — the answer the frontend asks instead of deciding,
// in the manner of a Kubernetes SelfSubjectRulesReview.

// AccessPolicy is the board's access policy as a resource.
type AccessPolicy struct {
	Kind string           `json:"kind"`
	Spec AccessPolicySpec `json:"spec"`
}

// AccessPolicySpec is the policy: whether it is on, who may sign in, the
// admins, the roles (the built-in ones marked) and every team's entry.
type AccessPolicySpec struct {
	Enabled bool         `json:"enabled"`
	SignIn  AccessSignIn `json:"signIn"`
	Admins  []string     `json:"admins"`
	Roles   []AccessRole `json:"roles"`
	Teams   []AccessTeam `json:"teams"`
}

// AccessSignIn is the allowlist: restricted, only its logins (and the
// admins and members) sign in.
type AccessSignIn struct {
	Restricted bool     `json:"restricted"`
	Logins     []string `json:"logins"`
}

// AccessRole is a named set of rules.
type AccessRole struct {
	Name    string       `json:"name"`
	Builtin bool         `json:"builtin,omitempty"`
	Rules   []AccessRule `json:"rules"`
}

// AccessRule grants verbs on resources ("*" for all).
type AccessRule struct {
	Resources []string `json:"resources"`
	Verbs     []string `json:"verbs"`
}

// AccessTeam is a team's entry; the empty team is the no-team group.
type AccessTeam struct {
	Team       string          `json:"team"`
	Visibility string          `json:"visibility"`
	Members    []AccessBinding `json:"members"`
}

// AccessBinding is one member and their role.
type AccessBinding struct {
	Login string `json:"login"`
	Role  string `json:"role"`
}

// AccessReview is what the visitor may do.
type AccessReview struct {
	Kind   string             `json:"kind"`
	Status AccessReviewStatus `json:"status"`
}

// AccessReviewStatus: the policy on or off, the visitor an admin or not,
// whether they may manage the policy, and per team they may see their
// role and verbs.
type AccessReviewStatus struct {
	Login   string             `json:"login,omitempty"`
	Enabled bool               `json:"enabled"`
	Admin   bool               `json:"admin"`
	Manage  bool               `json:"manage"`
	Teams   []AccessTeamReview `json:"teams"`
}

// AccessTeamReview is one team as the visitor may use it.
type AccessTeamReview struct {
	Team       string      `json:"team"`
	Visibility string      `json:"visibility"`
	Role       string      `json:"role,omitempty"`
	Verbs      AccessVerbs `json:"verbs"`
}

// AccessVerbs are the verbs per resource.
type AccessVerbs struct {
	Team     []string `json:"team"`
	Backlog  []string `json:"backlog"`
	Strategy []string `json:"strategy"`
}

// BoardTeams is a board's teams in board order, the no-team group ("")
// included — the teams an access answer speaks about.
func BoardTeams(bd board.Board) []string {
	out := []string{}
	seen := map[string]bool{}
	add := func(t string) {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	if _, ok := bd.SprintStates[""]; !ok {
		add("")
	}
	for _, t := range bd.TeamOrder {
		add(t)
	}
	for _, t := range slices.Sorted(maps.Keys(bd.SprintStates)) {
		add(t)
	}
	return out
}

func strs[T ~string](xs []T) []string {
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		out = append(out, string(x))
	}
	return out
}

func typed[T ~string](xs []string) []T {
	out := make([]T, 0, len(xs))
	for _, x := range xs {
		out = append(out, T(x))
	}
	return out
}

func nonNilStrings(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return slices.Clone(xs)
}

func visibilityOf(ta board.TeamAccess) string {
	if ta.Private() {
		return string(board.VisibilityPrivate)
	}
	return string(board.VisibilityPublic)
}

// AccessPolicyOf is the policy as a resource, every team in the given order
// (the board's), a team with no entry public with no members. Nil is the
// disabled policy.
func AccessPolicyOf(p *board.Policy, teams []string) AccessPolicy {
	spec := AccessPolicySpec{Enabled: p.Enabled(), SignIn: AccessSignIn{Logins: []string{}}, Admins: []string{}, Roles: []AccessRole{}, Teams: []AccessTeam{}}
	for _, r := range board.BuiltinRoles() {
		spec.Roles = append(spec.Roles, roleOf(r, true))
	}
	if p != nil {
		spec.SignIn = AccessSignIn{Restricted: p.SignInRestricted, Logins: nonNilStrings(p.SignIn)}
		spec.Admins = nonNilStrings(p.Admins)
		for _, r := range p.Roles {
			spec.Roles = append(spec.Roles, roleOf(r, false))
		}
	}
	for _, name := range teams {
		var ta board.TeamAccess
		if p != nil {
			ta = p.Teams[name]
		}
		t := AccessTeam{Team: name, Visibility: visibilityOf(ta), Members: []AccessBinding{}}
		for _, m := range ta.Members {
			t.Members = append(t.Members, AccessBinding{Login: m.Login, Role: m.Role})
		}
		spec.Teams = append(spec.Teams, t)
	}
	return AccessPolicy{Kind: "AccessPolicy", Spec: spec}
}

func roleOf(r board.Role, builtin bool) AccessRole {
	out := AccessRole{Name: r.Name, Builtin: builtin, Rules: []AccessRule{}}
	for _, rule := range r.Rules {
		out.Rules = append(out.Rules, AccessRule{Resources: strs(rule.Resources), Verbs: strs(rule.Verbs)})
	}
	return out
}

// Policy is the spec as the board's policy, nil when disabled. Built-in
// roles in the spec are dropped — they are not the board's to define — and
// a team entry that says nothing (public, nobody) is no entry.
func (s AccessPolicySpec) Policy() *board.Policy {
	if !s.Enabled {
		return nil
	}
	p := &board.Policy{SignInRestricted: s.SignIn.Restricted, SignIn: slices.Clone(s.SignIn.Logins),
		Admins: slices.Clone(s.Admins), Teams: map[string]board.TeamAccess{}}
	for _, r := range s.Roles {
		if r.Builtin {
			continue
		}
		role := board.Role{Name: r.Name}
		for _, rule := range r.Rules {
			role.Rules = append(role.Rules, board.Rule{Resources: typed[board.Resource](rule.Resources), Verbs: typed[board.Verb](rule.Verbs)})
		}
		p.Roles = append(p.Roles, role)
	}
	for _, t := range s.Teams {
		ta := board.TeamAccess{Visibility: board.Visibility(t.Visibility)}
		for _, m := range t.Members {
			ta.Members = append(ta.Members, board.Binding{Login: m.Login, Role: m.Role})
		}
		if !ta.Private() && len(ta.Members) == 0 && (t.Visibility == "" || t.Visibility == string(board.VisibilityPublic)) {
			continue
		}
		p.Teams[t.Team] = ta
	}
	return p
}

// AccessReviewOf is what login may do, for the teams given (the ones their
// board shows). manage says whether they may write the policy.
func AccessReviewOf(p *board.Policy, login string, manage bool, teams []string) AccessReview {
	st := AccessReviewStatus{Login: login, Enabled: p.Enabled(), Admin: p.Admin(login), Manage: manage, Teams: []AccessTeamReview{}}
	for _, name := range teams {
		if !p.TeamVisible(login, name) {
			continue
		}
		var ta board.TeamAccess
		if p != nil {
			ta = p.Teams[name]
		}
		g := p.Grant(login, name)
		verbs := func(r board.Resource) []string {
			out := []string{}
			for _, v := range []board.Verb{board.VerbView, board.VerbEdit} {
				if g.Allows(r, v) {
					out = append(out, string(v))
				}
			}
			return out
		}
		role, _ := p.Member(login, name)
		st.Teams = append(st.Teams, AccessTeamReview{Team: name, Visibility: visibilityOf(ta), Role: role,
			Verbs: AccessVerbs{Team: verbs(board.ResourceTeam), Backlog: verbs(board.ResourceBacklog), Strategy: verbs(board.ResourceStrategy)}})
	}
	return AccessReview{Kind: "AccessReview", Status: st}
}
