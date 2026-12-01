package gitstore

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/aenix-io/aeman/pkg/board"
)

// The access policy (docs/design/access.md) is two kinds of roster file in
// the PRIMARY repository, read from there only:
//
//	access/policy.yaml        — sign-in allowlist, admins, the board's roles;
//	                            its presence is what turns the policy on
//	access/teams/<id>.yaml    — one team's visibility and members, by the
//	                            team's roster id ("_" is the no-team group)
//
// Both keep unknown top-level keys on rewrite, like every roster file.

// AccessPolicyPath is the policy file.
const AccessPolicyPath = "access/policy.yaml"

// AccessTeamPath is a team's access entry.
func AccessTeamPath(id string) string { return "access/teams/" + id + ".yaml" }

// NoTeamID is the no-team group's roster id.
const NoTeamID = "_"

// AccessPolicyFile is access/policy.yaml.
type AccessPolicyFile struct {
	// SignInRestricted is the signIn key being present — an empty list
	// included: then only its logins, the admins and the members sign in.
	SignInRestricted bool
	SignIn           []string
	Admins           []string
	Roles            []board.Role
	Extra            []ExtraField
}

// AccessTeamFile is access/teams/<id>.yaml.
type AccessTeamFile struct {
	Visibility string
	Members    []board.Binding
	Extra      []ExtraField
}

// AccessTeam is one team entry with its id.
type AccessTeam struct {
	ID string
	AccessTeamFile
}

type yamlRule struct {
	Resources []board.Resource `yaml:"resources,flow"`
	Verbs     []board.Verb     `yaml:"verbs,flow"`
}

type yamlRole struct {
	Name  string     `yaml:"name"`
	Rules []yamlRule `yaml:"rules"`
}

type yamlBinding struct {
	Login string `yaml:"login"`
	Role  string `yaml:"role"`
}

// marshalKey writes one known key through the YAML encoder.
func (w *yamlWriter) marshalKey(key string, val any) error {
	out, err := yaml.Marshal(map[string]any{key: val})
	if err != nil {
		return fmt.Errorf("gitstore: encode %s: %w", key, err)
	}
	w.b.Write(out)
	return nil
}

// EncodeAccessPolicy renders the policy file.
func EncodeAccessPolicy(f AccessPolicyFile) ([]byte, error) {
	var w yamlWriter
	if f.SignInRestricted {
		if err := w.marshalKey("signIn", nonNil(f.SignIn)); err != nil {
			return nil, err
		}
	}
	if len(f.Admins) > 0 {
		if err := w.marshalKey("admins", f.Admins); err != nil {
			return nil, err
		}
	}
	if len(f.Roles) > 0 {
		roles := make([]yamlRole, 0, len(f.Roles))
		for _, r := range f.Roles {
			yr := yamlRole{Name: r.Name, Rules: []yamlRule{}}
			for _, rule := range r.Rules {
				yr.Rules = append(yr.Rules, yamlRule(rule))
			}
			roles = append(roles, yr)
		}
		if err := w.marshalKey("roles", roles); err != nil {
			return nil, err
		}
	}
	return w.finish(f.Extra)
}

func nonNil(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}

// DecodeAccessPolicy parses the policy file; unknown keys are kept.
func DecodeAccessPolicy(data []byte) (AccessPolicyFile, error) {
	var f AccessPolicyFile
	var decErr error
	keep := func(err error) {
		if err != nil && decErr == nil {
			decErr = err
		}
	}
	extra, err := each(data, func(key string, val *yaml.Node) bool {
		switch key {
		case "signIn":
			f.SignInRestricted = true
			keep(val.Decode(&f.SignIn))
		case "admins":
			keep(val.Decode(&f.Admins))
		case "roles":
			var roles []yamlRole
			keep(val.Decode(&roles))
			for _, r := range roles {
				role := board.Role{Name: r.Name}
				for _, rule := range r.Rules {
					role.Rules = append(role.Rules, board.Rule(rule))
				}
				f.Roles = append(f.Roles, role)
			}
		default:
			return false
		}
		return true
	})
	f.Extra = extra
	if err == nil {
		err = decErr
	}
	return f, err
}

// EncodeAccessTeam renders a team's access entry.
func EncodeAccessTeam(f AccessTeamFile) ([]byte, error) {
	var w yamlWriter
	w.str("visibility", f.Visibility)
	if len(f.Members) > 0 {
		ms := make([]yamlBinding, 0, len(f.Members))
		for _, m := range f.Members {
			ms = append(ms, yamlBinding(m))
		}
		if err := w.marshalKey("members", ms); err != nil {
			return nil, err
		}
	}
	return w.finish(f.Extra)
}

// DecodeAccessTeam parses a team's access entry; unknown keys are kept.
func DecodeAccessTeam(data []byte) (AccessTeamFile, error) {
	var f AccessTeamFile
	var decErr error
	extra, err := each(data, func(key string, val *yaml.Node) bool {
		switch key {
		case "visibility":
			f.Visibility = val.Value
		case "members":
			var ms []yamlBinding
			if e := val.Decode(&ms); e != nil {
				decErr = e
			}
			for _, m := range ms {
				f.Members = append(f.Members, board.Binding(m))
			}
		default:
			return false
		}
		return true
	})
	f.Extra = extra
	if err == nil {
		err = decErr
	}
	return f, err
}

// parseAccessPath classifies a path under access/.
func parseAccessPath(parts []string) (PathKind, []string, bool) {
	switch {
	case len(parts) == 2 && parts[1] == "policy.yaml":
		return PathAccessPolicy, nil, true
	case len(parts) == 3 && parts[1] == "teams" && strings.HasSuffix(parts[2], ".yaml") && len(parts[2]) > len(".yaml"):
		return PathAccessTeam, []string{strings.TrimSuffix(parts[2], ".yaml")}, true
	}
	return PathUnknown, nil, false
}

// policyOf compiles the snapshot's access files into the board's policy:
// nil without a policy file; team entries named by the team's current name
// ("_" is the no-team group), an entry for a team the board lacks dropped.
func policyOf(s Snapshot) *board.Policy {
	if s.AccessPolicy == nil {
		return nil
	}
	f := s.AccessPolicy
	p := &board.Policy{
		SignInRestricted: f.SignInRestricted,
		SignIn:           slices.Clone(f.SignIn),
		Admins:           slices.Clone(f.Admins),
		Roles:            slices.Clone(f.Roles),
		Teams:            map[string]board.TeamAccess{},
	}
	names := map[string]string{NoTeamID: ""}
	for _, t := range s.Teams {
		if t.ID != NoTeamID {
			names[t.ID] = t.Name
		}
	}
	for _, t := range s.AccessTeams {
		name, ok := names[t.ID]
		if !ok {
			continue
		}
		p.Teams[name] = board.TeamAccess{ID: t.ID, Visibility: board.Visibility(t.Visibility), Members: slices.Clone(t.Members)}
	}
	return p
}

// SetAccess writes the board's whole access policy as one change: the
// policy file, an entry per team that has members or is private, and the
// removal of every other team entry; nil removes every access file, which
// turns the policy off. Team entries are stored by the id each carries (the
// caller resolves names). Unknown keys of the files rewritten are kept.
func (b *Backend) SetAccess(ctx context.Context, _ board.Board, p *board.Policy) error {
	s, err := b.snapshot(ctx)
	if err != nil {
		return err
	}
	var writes []FileWrite
	old := map[string]AccessTeam{}
	for _, t := range s.AccessTeams {
		old[t.ID] = t
	}
	keepIDs := map[string]bool{}
	if p != nil {
		f := AccessPolicyFile{SignInRestricted: p.SignInRestricted, SignIn: slices.Clone(p.SignIn),
			Admins: slices.Clone(p.Admins), Roles: slices.Clone(p.Roles)}
		if s.AccessPolicy != nil {
			f.Extra = s.AccessPolicy.Extra
		}
		out, err := EncodeAccessPolicy(f)
		if err != nil {
			return err
		}
		writes = append(writes, FileWrite{Path: AccessPolicyPath, Data: out})
		for name, ta := range p.Teams {
			if ta.ID == "" {
				return fmt.Errorf("gitstore: access entry for team %q has no id", name)
			}
			if !ta.Private() && len(ta.Members) == 0 {
				continue
			}
			keepIDs[ta.ID] = true
			tf := AccessTeamFile{Visibility: string(ta.Visibility), Members: slices.Clone(ta.Members)}
			if o, ok := old[ta.ID]; ok {
				tf.Extra = o.Extra
			}
			out, err := EncodeAccessTeam(tf)
			if err != nil {
				return err
			}
			writes = append(writes, FileWrite{Path: AccessTeamPath(ta.ID), Data: out})
		}
	} else if s.AccessPolicy != nil {
		writes = append(writes, FileWrite{Path: AccessPolicyPath, Data: nil})
	}
	for id := range old {
		if !keepIDs[id] {
			writes = append(writes, FileWrite{Path: AccessTeamPath(id), Data: nil})
		}
	}
	slices.SortFunc(writes, func(a, b FileWrite) int { return strings.Compare(a.Path, b.Path) })
	summary := "set the access policy"
	if p == nil {
		summary = "turn the access policy off"
	}
	return b.writeAll(ctx, "access", summary, nil, writes)
}
