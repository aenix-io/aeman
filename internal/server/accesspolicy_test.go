package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aenix-io/aeman/pkg/gitstore"
)

// AC13–AC20 — the access policy enforced by the server (docs/design/access.md):
// on REST, on the watch stream and on MCP alike, inside the forge's own
// per-repository rights, which stay the outer gate.

const (
	policyFile = "signIn: [listed]\nadmins: [root]\n"
	portalFile = "members:\n  - login: ed\n    role: editor\n  - login: vi\n    role: viewer\n"
	opsFile    = "visibility: private\nmembers:\n  - login: op\n    role: editor\n"
)

// policyBoard seeds one repository with two teams — portal (public: ed
// edits, vi views) and ops (private: op edits) — a card of each, a parked
// portal card, and the policy files when withPolicy.
func policyBoard(t *testing.T, withPolicy bool) *Server {
	t.Helper()
	remote := gitRemoteN(t, "shared")
	files := map[string]string{
		gitstore.BoardPath:                        "schema: 4\ntitle: t\n",
		gitstore.TeamPath("_"):                    "rank: a\ncreated: 2026-06-01T08:00:00Z\n",
		gitstore.TeamPath("01JB4TEAM"):            "name: portal\nrank: b\ncreated: 2026-06-01T08:00:00Z\nsprint:\n  current: 2026-08-24\n",
		gitstore.TeamPath("01JB4OPS"):             "name: ops\nrank: c\ncreated: 2026-06-01T08:00:00Z\nsprint:\n  current: 2026-08-24\n",
		"cards/a/1/01JB4K2E7QZMX3R8V0N5T9WYA1.md": "---\ntitle: portal-work\nteam: portal\nzone: yellow\nsprint: 2026-08-24\nrank: a\ncreated: 2026-08-26T09:14:03Z\n---\n",
		"cards/b/2/01JB4K2E7QZMX3R8V0N5T9WYB2.md": "---\ntitle: portal-parked\nteam: portal\nparked: true\nrank: b\ncreated: 2026-08-26T09:15:03Z\n---\n",
		"cards/c/3/01JB4K2E7QZMX3R8V0N5T9WYC3.md": "---\ntitle: ops-secret\nteam: ops\nzone: yellow\nsprint: 2026-08-24\nrank: c\ncreated: 2026-08-26T09:16:03Z\n---\n",
	}
	if withPolicy {
		files[gitstore.AccessPolicyPath] = policyFile
		files[gitstore.AccessTeamPath("01JB4TEAM")] = portalFile
		files[gitstore.AccessTeamPath("01JB4OPS")] = opsFile
	}
	seedRemoteFiles(t, remote, files)
	everyone := map[string]*domainRights{}
	for _, l := range []string{"root", "ed", "vi", "op", "listed", "stranger"} {
		everyone[l] = rightsOn([]string{"shared"}, []string{"shared"})
	}
	return gitModeServerOver(t, fakeAccess{byLogin: everyone}, remote)
}

func titlesAs(t *testing.T, srv *Server, login string) []string {
	t.Helper()
	rec := doAs(t, srv, login, http.MethodGet, "/api/v1/views/all/cards", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET cards as %s: %d %s", login, rec.Code, rec.Body.String())
	}
	var list struct {
		Items []struct {
			Spec struct{ Title string } `json:"spec"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range list.Items {
		out = append(out, it.Spec.Title)
	}
	slices.Sort(out)
	return out
}

// AC13 — a board without access files behaves exactly as before: everyone
// the forge lets read signs in, sees every card and edits what the forge
// lets them write; the review says the policy is off and anyone who may
// write the primary may turn it on.
func TestABoardWithNoPolicyIsOpenAsBefore(t *testing.T) {
	srv := policyBoard(t, false)
	if got := titlesAs(t, srv, "stranger"); !slices.Equal(got, []string{"ops-secret", "portal-parked", "portal-work"}) {
		t.Fatalf("stranger sees %v", got)
	}
	uid := cardUID(t, srv, "stranger", "ops-secret")
	if rec := doAs(t, srv, "stranger", http.MethodPatch, "/api/v1/cards/"+uid, `{"progress":60}`); rec.Code != http.StatusOK {
		t.Fatalf("stranger edit with no policy: %d %s", rec.Code, rec.Body.String())
	}
	rec := doAs(t, srv, "stranger", http.MethodGet, "/api/v1/access/review", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("review: %d %s", rec.Code, rec.Body.String())
	}
	var rv struct {
		Status struct {
			Enabled, Admin, Manage bool
		} `json:"status"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &rv)
	if rv.Status.Enabled || rv.Status.Admin || !rv.Status.Manage {
		t.Fatalf("review with no policy = %+v", rv.Status)
	}
}

// AC14 — the allowlist is a gate in front of every route: an unlisted login
// is refused with signInRefused; the listed, the admins and the members are
// let in.
func TestTheSignInAllowlist(t *testing.T) {
	srv := policyBoard(t, true)
	rec := doAs(t, srv, "stranger", http.MethodGet, "/api/v1/board", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("stranger: %d %s, want 403", rec.Code, rec.Body.String())
	}
	if p := decodeProblem(t, rec); p.Code != "signInRefused" {
		t.Fatalf("code = %q, want signInRefused", p.Code)
	}
	for _, l := range []string{"listed", "root", "ed", "op"} {
		if rec := doAs(t, srv, l, http.MethodGet, "/api/v1/board", ""); rec.Code != http.StatusOK {
			t.Errorf("%s refused: %d %s", l, rec.Code, rec.Body.String())
		}
	}
}

// AC15 — reads follow the policy: a private team's cards and roster entry
// are absent for a non-member; members and admins see them.
func TestReadsFollowThePolicy(t *testing.T) {
	srv := policyBoard(t, true)
	if got := titlesAs(t, srv, "listed"); !slices.Equal(got, []string{"portal-parked", "portal-work"}) {
		t.Fatalf("listed sees %v", got)
	}
	if got := titlesAs(t, srv, "op"); !slices.Contains(got, "ops-secret") {
		t.Fatalf("a member of ops sees %v", got)
	}
	if got := titlesAs(t, srv, "root"); len(got) != 3 {
		t.Fatalf("an admin sees %v", got)
	}
	rec := doAs(t, srv, "listed", http.MethodGet, "/api/v1/board", "")
	if strings.Contains(rec.Body.String(), `"ops"`) {
		t.Fatalf("the private team's name reached a non-member: %s", rec.Body.String())
	}
	// A card by uid is no way around it.
	uid := cardUID(t, srv, "root", "ops-secret")
	if rec := doAs(t, srv, "listed", http.MethodGet, "/api/v1/cards/"+uid, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("a hidden card by uid: %d, want 404", rec.Code)
	}
}

// AC16 — writes follow the policy: a viewer is refused, an editor writes, a
// move into a team needs edit there too, and the sprint door (capacity,
// carry-over) needs edit on the team's Team view.
func TestWritesFollowThePolicy(t *testing.T) {
	srv := policyBoard(t, true)
	uid := cardUID(t, srv, "ed", "portal-work")
	if rec := doAs(t, srv, "vi", http.MethodPatch, "/api/v1/cards/"+uid, `{"progress":60}`); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer edit: %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := doAs(t, srv, "ed", http.MethodPatch, "/api/v1/cards/"+uid, `{"progress":60}`); rec.Code != http.StatusOK {
		t.Fatalf("editor edit: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doAs(t, srv, "ed", http.MethodPatch, "/api/v1/cards/"+uid, `{"team":"ops"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("move into a team the editor cannot edit: %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := doAs(t, srv, "vi", http.MethodPost, "/api/v1/teams/actions/capacity", `{"team":"portal","points":10}`); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer team capacity: %d, want 403", rec.Code)
	}
	if rec := doAs(t, srv, "ed", http.MethodPost, "/api/v1/teams/actions/capacity", `{"team":"portal","points":10}`); rec.Code != http.StatusNoContent {
		t.Fatalf("editor team capacity: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doAs(t, srv, "vi", http.MethodPost, "/api/v1/sprints/actions/carry-over", `{"team":"portal"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer carry-over: %d %s, want 403", rec.Code, rec.Body.String())
	}
	// Creating a card is editing the place it is born in.
	if rec := doAs(t, srv, "vi", http.MethodPost, "/api/v1/views/all/cards", `{"title":"new","team":"portal","parked":true}`); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer create: %d %s, want 403", rec.Code, rec.Body.String())
	}
}

// AC17 — the board's roster (teams, customers, people's capacity) is the
// admins' once a policy is on.
func TestRosterWritesAreTheAdmins(t *testing.T) {
	srv := policyBoard(t, true)
	if rec := doAs(t, srv, "ed", http.MethodPost, "/api/v1/customers", `{"name":"Acme"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("editor adds a customer: %d, want 403", rec.Code)
	}
	if rec := doAs(t, srv, "ed", http.MethodPost, "/api/v1/teams/actions/rename", `{"team":"portal","to":"web"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("editor renames a team: %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := doAs(t, srv, "root", http.MethodPost, "/api/v1/customers", `{"name":"Acme"}`); rec.Code != http.StatusCreated {
		t.Fatalf("admin adds a customer: %d %s", rec.Code, rec.Body.String())
	}
	// A renamed private team stays private: the entry follows the id.
	if rec := doAs(t, srv, "root", http.MethodPost, "/api/v1/teams/actions/rename", `{"team":"ops","to":"platform"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("admin renames: %d %s", rec.Code, rec.Body.String())
	}
	if got := titlesAs(t, srv, "listed"); slices.Contains(got, "ops-secret") {
		t.Fatalf("a renamed private team became public: %v", got)
	}
}

// AC18 — the review is the one answer the frontend asks: per visible team,
// the visitor's role and verbs; private teams of others are not named.
func TestTheAccessReview(t *testing.T) {
	srv := policyBoard(t, true)
	var rv struct {
		Status struct {
			Login                  string
			Enabled, Admin, Manage bool
			Teams                  []struct {
				Team, Visibility, Role string
				Verbs                  map[string][]string
			}
		} `json:"status"`
	}
	rec := doAs(t, srv, "vi", http.MethodGet, "/api/v1/access/review", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("review: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rv); err != nil {
		t.Fatal(err)
	}
	if !rv.Status.Enabled || rv.Status.Admin || rv.Status.Manage || rv.Status.Login != "vi" {
		t.Fatalf("status = %+v", rv.Status)
	}
	var portal bool
	for _, tm := range rv.Status.Teams {
		if tm.Team == "ops" {
			t.Fatal("a private team of others was named")
		}
		if tm.Team == "portal" {
			portal = true
			if tm.Role != "viewer" || !slices.Equal(tm.Verbs["team"], []string{"view"}) {
				t.Fatalf("portal = %+v", tm)
			}
		}
	}
	if !portal {
		t.Fatal("portal missing from the review")
	}
}

// AC19 — the policy is managed through the API by the admins only, read and
// written whole; a change applies at once, and a policy that drops its
// writer from the admins is refused.
func TestManagingThePolicy(t *testing.T) {
	srv := policyBoard(t, true)
	if rec := doAs(t, srv, "ed", http.MethodGet, "/api/v1/access", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin reads the policy: %d", rec.Code)
	}
	rec := doAs(t, srv, "root", http.MethodGet, "/api/v1/access", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("admin reads the policy: %d %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Spec json.RawMessage `json:"spec"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	// Make portal private as well; listed loses it at once.
	spec := `{"enabled":true,"signIn":{"restricted":true,"logins":["listed"]},"admins":["root"],"roles":[],` +
		`"teams":[{"team":"portal","visibility":"private","members":[{"login":"ed","role":"editor"}]},` +
		`{"team":"ops","visibility":"private","members":[{"login":"op","role":"editor"}]}]}`
	if rec := doAs(t, srv, "ed", http.MethodPut, "/api/v1/access", spec); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin writes the policy: %d", rec.Code)
	}
	if rec := doAs(t, srv, "root", http.MethodPut, "/api/v1/access", spec); rec.Code != http.StatusOK {
		t.Fatalf("admin writes the policy: %d %s", rec.Code, rec.Body.String())
	}
	if got := titlesAs(t, srv, "listed"); len(got) != 0 {
		t.Fatalf("after portal went private, listed sees %v", got)
	}
	lockout := strings.Replace(spec, `"admins":["root"]`, `"admins":["ed"]`, 1)
	rec = doAs(t, srv, "root", http.MethodPut, "/api/v1/access", lockout)
	if rec.Code != http.StatusUnprocessableEntity || decodeProblem(t, rec).Code != "accessLockout" {
		t.Fatalf("lockout: %d %s", rec.Code, rec.Body.String())
	}
	bad := strings.Replace(spec, `"role":"editor"`, `"role":"boss"`, 1)
	rec = doAs(t, srv, "root", http.MethodPut, "/api/v1/access", bad)
	if rec.Code != http.StatusUnprocessableEntity || decodeProblem(t, rec).Code != "invalidPolicy" {
		t.Fatalf("bad role: %d %s", rec.Code, rec.Body.String())
	}
	// Off: everyone again.
	if rec := doAs(t, srv, "root", http.MethodPut, "/api/v1/access", `{"enabled":false,"signIn":{"restricted":false,"logins":[]},"admins":[],"roles":[],"teams":[]}`); rec.Code != http.StatusOK {
		t.Fatalf("turning it off: %d %s", rec.Code, rec.Body.String())
	}
	if got := titlesAs(t, srv, "stranger"); len(got) != 3 {
		t.Fatalf("after turning it off the stranger sees %v", got)
	}
}

// AC20 — the watch stream is filtered per visitor by the same rules, and a
// change of the policy ends every watch (410), so each client re-lists
// under the new rules rather than holding cards it may no longer see.
func TestTheWatchFollowsThePolicy(t *testing.T) {
	srv := policyBoard(t, true)
	uidOps := cardUID(t, srv, "root", "ops-secret")
	key := storeKey(srv.gitBoard())
	resources := map[string]bool{"cards": true, "sprints": true, "ordering": true}
	listed := rightsOn([]string{"shared"}, nil).as("listed")
	sub, cancel := srv.store.subscribeAs(key, "listed-tab", nil, resources, listed)
	defer cancel()
	if rec := doAs(t, srv, "op", http.MethodPatch, "/api/v1/cards/"+uidOps, `{"progress":60}`); rec.Code != http.StatusOK {
		t.Fatalf("op edits: %d %s", rec.Code, rec.Body.String())
	}
	ctx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	srv.store.waitDrained(ctx)
	if titles := cardTitles(drainFrames(t, sub), "MODIFIED"); len(titles) != 0 {
		t.Fatalf("a non-member was sent a private team's card: %v", titles)
	}
	spec := `{"enabled":true,"signIn":{"restricted":false,"logins":[]},"admins":["root"],"roles":[],"teams":[]}`
	if rec := doAs(t, srv, "root", http.MethodPut, "/api/v1/access", spec); rec.Code != http.StatusOK {
		t.Fatalf("policy change: %d %s", rec.Code, rec.Body.String())
	}
	select {
	case <-sub.gone:
	case <-time.After(5 * time.Second):
		t.Fatal("the watch survived a change of the policy")
	}
}
