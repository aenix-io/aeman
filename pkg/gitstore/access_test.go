package gitstore

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/aenix-io/aeman/pkg/board"
)

// The access policy lives in the primary repository under access/
// (docs/design/git-backend.md, "Access"): access/policy.yaml — whose
// presence turns the policy on — and one access/teams/<team-id>.yaml per
// team that has an entry. Both are roster files: YAML, unknown keys kept.

func TestAccessPathsParse(t *testing.T) {
	if AccessPolicyPath != "access/policy.yaml" || AccessTeamPath("01JB4TEAM") != "access/teams/01JB4TEAM.yaml" {
		t.Fatalf("paths = %q %q", AccessPolicyPath, AccessTeamPath("01JB4TEAM"))
	}
	if kind, _ := ParsePath("access/policy.yaml"); kind != PathAccessPolicy {
		t.Fatalf("policy path kind = %v", kind)
	}
	if kind, ids := ParsePath("access/teams/_.yaml"); kind != PathAccessTeam || len(ids) != 1 || ids[0] != "_" {
		t.Fatalf("team access path = %v %v", kind, ids)
	}
	if kind, _ := ParsePath("access/other.yaml"); kind != PathUnknown {
		t.Fatalf("an unknown file under access/ is not the layout: %v", kind)
	}
}

func TestAccessFilesRoundTripAndKeepUnknownKeys(t *testing.T) {
	in := "signIn:\n  - alice\nadmins:\n  - root\nroles:\n  - name: planner\n    rules:\n      - resources: [strategy]\n        verbs: [view, edit]\nnote: kept\n"
	f, err := DecodeAccessPolicy([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	want := AccessPolicyFile{SignInRestricted: true, SignIn: []string{"alice"}, Admins: []string{"root"},
		Roles: []board.Role{{Name: "planner", Rules: []board.Rule{{Resources: []board.Resource{"strategy"}, Verbs: []board.Verb{"view", "edit"}}}}}}
	f2 := f
	f2.Extra = nil
	if !reflect.DeepEqual(f2, want) {
		t.Fatalf("decoded %+v\nwant %+v", f2, want)
	}
	out, err := EncodeAccessPolicy(f)
	if err != nil {
		t.Fatal(err)
	}
	again, err := DecodeAccessPolicy(out)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again.Roles, want.Roles) || !strings.Contains(string(out), "note: kept") {
		t.Fatalf("rewrite lost something:\n%s", out)
	}

	// An empty allowlist is a restricted one, and says so in the file.
	out, _ = EncodeAccessPolicy(AccessPolicyFile{SignInRestricted: true})
	if back, _ := DecodeAccessPolicy(out); !back.SignInRestricted || len(back.SignIn) != 0 {
		t.Fatalf("empty allowlist lost:\n%s", out)
	}
	// No key: everyone the forge lets in.
	if back, _ := DecodeAccessPolicy([]byte("admins: [root]\n")); back.SignInRestricted {
		t.Fatal("no signIn key restricted sign-in")
	}

	tf, err := DecodeAccessTeam([]byte("visibility: private\nmembers:\n  - login: alice\n    role: editor\nlead: kept\n"))
	if err != nil {
		t.Fatal(err)
	}
	if tf.Visibility != "private" || !reflect.DeepEqual(tf.Members, []board.Binding{{Login: "alice", Role: "editor"}}) {
		t.Fatalf("team access = %+v", tf)
	}
	tout, _ := EncodeAccessTeam(tf)
	if !strings.Contains(string(tout), "lead: kept") || !strings.Contains(string(tout), "login: alice") {
		t.Fatalf("team rewrite:\n%s", tout)
	}
}

// A board with no access/policy.yaml has no policy — whatever team entries
// lie about. With one, the team entries are read by team id and named by
// the team's CURRENT name, "_" being the no-team group; an entry for a team
// the board does not have is ignored.
func TestThePolicyIsReadFromThePrimaryByTeamID(t *testing.T) {
	files := map[string]string{
		BoardPath:                   "schema: 4\ntitle: b\n",
		TeamPath("_"):               "rank: a\n",
		TeamPath("01JB4TEAM"):       "name: portal\nrank: b\n",
		AccessTeamPath("01JB4TEAM"): "visibility: private\nmembers:\n  - login: alice\n    role: editor\n",
		AccessTeamPath("_"):         "members:\n  - login: bob\n    role: viewer\n",
		AccessTeamPath("GONE"):      "visibility: private\n",
	}
	s, err := LoadAll([]Domain{{Name: "shared", Repo: repoWith(t, files)}})
	if err != nil {
		t.Fatal(err)
	}
	if bd := boardFromSnapshotIn("shared", s); bd.Access != nil {
		t.Fatal("team entries without access/policy.yaml turned the policy on")
	}
	files[AccessPolicyPath] = "admins: [root]\n"
	closed := repoWith(t, map[string]string{AccessPolicyPath: "admins: [mallory]\n"})
	s, err = LoadAll([]Domain{{Name: "shared", Repo: repoWith(t, files)}, {Name: "closed", Repo: closed}})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Unknown) != 0 {
		t.Fatalf("access files are the layout, got unknown %v", s.Unknown)
	}
	p := boardFromSnapshotIn("shared", s).Access
	if p == nil {
		t.Fatal("policy not read")
	}
	if !reflect.DeepEqual(p.Admins, []string{"root"}) {
		t.Fatalf("admins = %v: only the primary's policy counts", p.Admins)
	}
	if got := p.Teams["portal"]; got.ID != "01JB4TEAM" || !got.Private() || len(got.Members) != 1 {
		t.Fatalf("portal = %+v", got)
	}
	if got := p.Teams[""]; got.ID != "_" || got.Members[0].Login != "bob" {
		t.Fatalf("no-team group = %+v", got)
	}
	if len(p.Teams) != 2 {
		t.Fatalf("an entry for a team the board lacks was kept: %+v", p.Teams)
	}
}

// SetAccess writes the whole policy as one commit: the policy file, an
// entry per team that has one, the entries of teams that no longer have one
// removed; nil removes every file, which turns the policy off.
func TestSetAccessWritesOneCommit(t *testing.T) {
	b, r := newBackend(t)
	ctx := context.Background()
	p := &board.Policy{Admins: []string{"root"}, Teams: map[string]board.TeamAccess{
		"portal": {ID: "01JB4TEAM", Visibility: board.VisibilityPrivate, Members: []board.Binding{{Login: "alice", Role: board.RoleEditor}}},
	}}
	before := r.Head()
	if err := b.SetAccess(ctx, board.Board{}, p); err != nil {
		t.Fatal(err)
	}
	if got := changedPaths(t, r, before, r.Head()); !reflect.DeepEqual(got, []string{AccessPolicyPath, AccessTeamPath("01JB4TEAM")}) {
		t.Fatalf("changed %v", got)
	}
	bd, err := b.LoadBoard(ctx, "b")
	if err != nil {
		t.Fatal(err)
	}
	if bd.Access == nil || !bd.Access.Teams["portal"].Private() {
		t.Fatalf("policy read back = %+v", bd.Access)
	}

	// The team loses its entry: its file goes.
	p2 := &board.Policy{Admins: []string{"root"}}
	mid := r.Head()
	if err := b.SetAccess(ctx, board.Board{}, p2); err != nil {
		t.Fatal(err)
	}
	if got := changedPaths(t, r, mid, r.Head()); !reflect.DeepEqual(got, []string{AccessTeamPath("01JB4TEAM")}) {
		t.Fatalf("changed %v", got)
	}

	// Off: every file goes, and the board is open again.
	if err := b.SetAccess(ctx, board.Board{}, nil); err != nil {
		t.Fatal(err)
	}
	if bd, _ := b.LoadBoard(ctx, "b"); bd.Access != nil {
		t.Fatal("policy still on after it was removed")
	}
}

// A replay over another writer's change to the same policy file keeps
// theirs where ours did not change the field (Rebase, field by field).
func TestAccessFilesMergeFieldByField(t *testing.T) {
	base := []byte("admins: [root]\nsignIn: [a]\n")
	ours := []byte("admins: [root, ed]\nsignIn: [a]\n")
	theirs := []byte("admins: [root]\nsignIn: [a, b]\n")
	merged, _, ok := mergeByKind(AccessPolicyPath, base, ours, theirs)
	if !ok {
		t.Fatal("policy file not mergeable")
	}
	f, _ := DecodeAccessPolicy(merged)
	if !reflect.DeepEqual(f.Admins, []string{"root", "ed"}) || !reflect.DeepEqual(f.SignIn, []string{"a", "b"}) {
		t.Fatalf("merged %+v", f)
	}
}
