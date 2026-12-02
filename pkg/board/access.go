package board

import (
	"errors"
	"fmt"
	"slices"
)

// Access control (docs/design/access.md, ADR 0005), modelled on Kubernetes
// RBAC. A team is the namespace; a Role is a named list of Rules, each
// granting Verbs on Resources; a team's Bindings give its members a role
// there; Admins are the cluster-admin binding. Nothing is allowed unless a
// rule allows it, rules only add, and there are no deny rules.
//
// The policy narrows what the forge already allows: a visitor reads and
// writes only repositories the forge says they may, and within those only
// the cards the policy grants. A board without a policy (Board.Access nil)
// is open, exactly as before the policy existed.

// Verb is what a rule allows: view or edit. Edit implies view — a right to
// change a card nobody lets you see is no right anyone means to give.
type Verb string

// Resource is a kind of card, by where it stands for the team it counts
// under (CardResources).
type Resource string

// Visibility is a team's: public (everyone signed in views its cards) or
// private (its members and the admins only).
type Visibility string

// The verbs, resources and visibilities the model has. "*" in a rule names
// every resource or every verb, as in a Kubernetes rule.
const (
	VerbView Verb = "view"
	VerbEdit Verb = "edit"
	VerbAll  Verb = "*"

	// ResourceTeam is a team's tasks in work: the Team view, and Carry over.
	ResourceTeam Resource = "team"
	// ResourceBacklog is a team's parked tasks: the Backlog.
	ResourceBacklog Resource = "backlog"
	// ResourceStrategy is a team's planning cards and everything under
	// them: the Strategy board.
	ResourceStrategy Resource = "strategy"
	ResourceAll      Resource = "*"

	VisibilityPublic  Visibility = "public"
	VisibilityPrivate Visibility = "private"

	// RoleViewer and RoleEditor are the built-in roles: view, and view and
	// edit, on every resource of the team. A policy may not redefine them.
	RoleViewer = "viewer"
	RoleEditor = "editor"
)

// AllResources lists the resources in their display order.
var AllResources = []Resource{ResourceTeam, ResourceBacklog, ResourceStrategy}

// Rule grants verbs on resources.
type Rule struct {
	Resources []Resource `json:"resources"`
	Verbs     []Verb     `json:"verbs"`
}

// Role is a named set of rules — a ClusterRole a team binds its members to.
type Role struct {
	Name  string `json:"name"`
	Rules []Rule `json:"rules"`
}

// Binding gives one login a role in a team — a RoleBinding with one subject.
// Being bound is being a member.
type Binding struct {
	Login string `json:"login"`
	Role  string `json:"role"`
}

// TeamAccess is one team's entry: its visibility and its members. A team
// with no entry is public with no members.
type TeamAccess struct {
	// ID is the team's roster id (its teams/<id>.yaml; "_" for the no-team
	// group) — what the entry is stored under, so a rename keeps it.
	ID         string     `json:"id,omitempty"`
	Visibility Visibility `json:"visibility,omitempty"`
	Members    []Binding  `json:"members,omitempty"`
}

// Private reports a private team; anything but "private" is public.
func (t TeamAccess) Private() bool { return t.Visibility == VisibilityPrivate }

// Policy is a board's access policy. Teams are keyed by team NAME ("" is
// the no-team group), which is how cards name them.
type Policy struct {
	// SignInRestricted limits sign-in to SignIn, the admins and the teams'
	// members; false lets in everyone the forge lets read the board.
	SignInRestricted bool
	SignIn           []string
	Admins           []string
	// Roles are the board's own roles, beside the built-in viewer and
	// editor.
	Roles []Role
	Teams map[string]TeamAccess
}

var builtinRoles = map[string]Role{
	RoleViewer: {Name: RoleViewer, Rules: []Rule{{Resources: []Resource{ResourceAll}, Verbs: []Verb{VerbView}}}},
	RoleEditor: {Name: RoleEditor, Rules: []Rule{{Resources: []Resource{ResourceAll}, Verbs: []Verb{VerbView, VerbEdit}}}},
}

// BuiltinRoles are the roles every policy has, in display order.
func BuiltinRoles() []Role { return []Role{builtinRoles[RoleViewer], builtinRoles[RoleEditor]} }

// Enabled reports a policy in force; a nil policy is none.
func (p *Policy) Enabled() bool { return p != nil }

// Admin reports a login the policy names an admin. With no policy nobody is
// one — and nobody needs to be.
func (p *Policy) Admin(login string) bool {
	return p != nil && login != "" && slices.Contains(p.Admins, login)
}

// Role is a role by name: a built-in, else the board's own.
func (p *Policy) Role(name string) (Role, bool) {
	if r, ok := builtinRoles[name]; ok {
		return r, true
	}
	if p == nil {
		return Role{}, false
	}
	for _, r := range p.Roles {
		if r.Name == name {
			return r, true
		}
	}
	return Role{}, false
}

// Member is the role a login is bound to in a team, if any.
func (p *Policy) Member(login, team string) (string, bool) {
	if p == nil || login == "" {
		return "", false
	}
	for _, m := range p.Teams[team].Members {
		if m.Login == login {
			return m.Role, true
		}
	}
	return "", false
}

// memberAnywhere reports a login bound in some team.
func (p *Policy) memberAnywhere(login string) bool {
	for team := range p.Teams {
		if _, ok := p.Member(login, team); ok {
			return true
		}
	}
	return false
}

// MaySignIn reports whether a login may use the board at all. With no
// allowlist everyone the forge lets in may; with one, its logins, the
// admins and every team's members.
func (p *Policy) MaySignIn(login string) bool {
	if p == nil || !p.SignInRestricted {
		return true
	}
	if login == "" {
		return false
	}
	return slices.Contains(p.SignIn, login) || p.Admin(login) || p.memberAnywhere(login)
}

// Grant is what a visitor may do in one team: resource → verbs.
type Grant map[Resource]map[Verb]bool

// FullGrant allows every verb on every resource.
func FullGrant() Grant {
	g := Grant{}
	for _, r := range AllResources {
		g.add(r, VerbEdit)
	}
	return g
}

// add grants a verb on a resource, expanding "*" and edit's view.
func (g Grant) add(r Resource, v Verb) {
	rs := []Resource{r}
	if r == ResourceAll {
		rs = AllResources
	}
	vs := []Verb{v}
	switch v {
	case VerbAll, VerbEdit:
		vs = []Verb{VerbView, VerbEdit}
	}
	for _, r := range rs {
		if g[r] == nil {
			g[r] = map[Verb]bool{}
		}
		for _, v := range vs {
			g[r][v] = true
		}
	}
}

// addRole grants a role's rules.
func (g Grant) addRole(role Role) {
	for _, rule := range role.Rules {
		for _, r := range rule.Resources {
			for _, v := range rule.Verbs {
				g.add(r, v)
			}
		}
	}
}

// Allows reports a verb on a resource.
func (g Grant) Allows(r Resource, v Verb) bool { return g[r][v] }

// Any reports some verb on some resource — the team is visible.
func (g Grant) Any() bool {
	for _, vs := range g {
		if vs[VerbView] {
			return true
		}
	}
	return false
}

// Grant is what a login may do in a team: everything with no policy or as
// an admin; else the member's role's rules, plus view on everything when
// the team is public. A role the policy does not define grants nothing.
func (p *Policy) Grant(login, team string) Grant {
	if p == nil || p.Admin(login) {
		return FullGrant()
	}
	g := Grant{}
	if name, ok := p.Member(login, team); ok {
		if role, ok := p.Role(name); ok {
			g.addRole(role)
		}
	}
	if !p.Teams[team].Private() && login != "" {
		g.addRole(builtinRoles[RoleViewer])
	}
	return g
}

// CanTeam reports a verb on a resource of a team.
func (p *Policy) CanTeam(login, team string, r Resource, v Verb) bool {
	return p.Grant(login, team).Allows(r, v)
}

// TeamVisible reports a team the login may see at all.
func (p *Policy) TeamVisible(login, team string) bool {
	return p == nil || p.Grant(login, team).Any()
}

// CardResources is what a card is for access: a planning card is Strategy;
// a task is Team while in work and Backlog while parked, and Strategy as
// well when a planning card stands above it (a review card, above its
// task). A roster entry is none of them.
func CardResources(ix *Index, c Card) []Resource {
	if IsStateTitle(c.Title) {
		return nil
	}
	if IsPlanning(c) {
		return []Resource{ResourceStrategy}
	}
	out := []Resource{ResourceTeam}
	if InBacklog(c) {
		out = []Resource{ResourceBacklog}
	}
	under := c
	if c.ReviewOf != "" {
		if task, ok := ix.Find(c.ReviewOf); ok {
			under = task
		}
	}
	if IsPlanning(under) || ix.HasPlanningAncestor(under) {
		out = append(out, ResourceStrategy)
	}
	return out
}

// CardAllowed decides a verb on a card from the grants per team: the card
// counts under its effective team (O3), and any of its resources allowing
// the verb is enough. A roster entry is viewed by whoever sees its team and
// edited by nobody here: renaming, reordering or removing a team is an
// admin's, and an admin is decided before the grants are asked (CanCard).
func CardAllowed(grants func(team string) Grant, ix *Index, c Card, v Verb) bool {
	if IsStateTitle(c.Title) {
		return v == VerbView && grants(c.Team).Any()
	}
	g := grants(ix.EffectiveTeam(c))
	for _, r := range CardResources(ix, c) {
		if g.Allows(r, v) {
			return true
		}
	}
	return false
}

// CanCard reports a verb on a card for a login.
func (p *Policy) CanCard(login string, ix *Index, c Card, v Verb) bool {
	if p == nil || p.Admin(login) {
		return true
	}
	return CardAllowed(func(team string) Grant { return p.Grant(login, team) }, ix, c, v)
}

// RenameTeam is the policy with a team's entry under its new name — a copy,
// since a policy is shared by every projection that holds it.
func (p *Policy) RenameTeam(from, to string) *Policy {
	if p == nil {
		return nil
	}
	ta, ok := p.Teams[from]
	if !ok || from == to {
		return p
	}
	out := *p
	out.Teams = make(map[string]TeamAccess, len(p.Teams))
	for name, e := range p.Teams {
		if name != from {
			out.Teams[name] = e
		}
	}
	out.Teams[to] = ta
	return &out
}

// ErrInvalidPolicy is a policy the model cannot hold.
var ErrInvalidPolicy = errors.New("invalid access policy")

// Validate refuses what the model cannot hold: a visibility, resource or
// verb it does not have, a role redefining a built-in or with no name, a
// binding to a role nobody defined, an empty login, a login bound twice in
// one team. A policy an external writer committed with such entries is
// still read — what it cannot mean grants nothing — but none is written.
func (p *Policy) Validate() error {
	if p == nil {
		return nil
	}
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{ErrInvalidPolicy}, args...)...)
	}
	for _, l := range append(slices.Clone(p.SignIn), p.Admins...) {
		if l == "" {
			return bad("an empty login")
		}
	}
	seenRole := map[string]bool{}
	for _, r := range p.Roles {
		if r.Name == "" {
			return bad("a role with no name")
		}
		if _, builtin := builtinRoles[r.Name]; builtin {
			return bad("role %q is built in", r.Name)
		}
		if seenRole[r.Name] {
			return bad("role %q defined twice", r.Name)
		}
		seenRole[r.Name] = true
		for _, rule := range r.Rules {
			for _, res := range rule.Resources {
				if res != ResourceAll && !slices.Contains(AllResources, res) {
					return bad("role %q: unknown resource %q", r.Name, res)
				}
			}
			for _, v := range rule.Verbs {
				if v != VerbView && v != VerbEdit && v != VerbAll {
					return bad("role %q: unknown verb %q", r.Name, v)
				}
			}
		}
	}
	for team, ta := range p.Teams {
		if ta.Visibility != "" && ta.Visibility != VisibilityPublic && ta.Visibility != VisibilityPrivate {
			return bad("team %q: unknown visibility %q", team, ta.Visibility)
		}
		seen := map[string]bool{}
		for _, m := range ta.Members {
			if m.Login == "" {
				return bad("team %q: a member with no login", team)
			}
			if seen[m.Login] {
				return bad("team %q: %s bound twice", team, m.Login)
			}
			seen[m.Login] = true
			if _, ok := p.Role(m.Role); !ok {
				return bad("team %q: %s bound to undefined role %q", team, m.Login, m.Role)
			}
		}
	}
	return nil
}
