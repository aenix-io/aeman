package mcpserver

import (
	"strings"
	"testing"

	"github.com/aenix-io/aeman/pkg/board"
	"github.com/aenix-io/aeman/pkg/boardservice/boardservicetest"
)

// AC21 — the access policy has the same doors on MCP as on REST: the review
// an agent reads before acting for somebody, and the whole policy read and
// written through the same service rules (a policy leaving its writer out of
// the admins is refused here exactly as there).
func TestAccessTools(t *testing.T) {
	fake := boardservicetest.New(nil, map[string]board.SprintState{"portal": {ItemID: "T1"}})
	cs := connect(t, Config{Board: "acme"}, fake)
	if got := textOf(call(t, cs, "access_review", map[string]any{})); !strings.Contains(got, `"enabled":false`) || !strings.Contains(got, `"team":"portal"`) {
		t.Fatalf("review with no policy: %s", got)
	}
	if got := textOf(call(t, cs, "get_access", map[string]any{})); !strings.Contains(got, `"name":"editor"`) {
		t.Fatalf("get_access lacks the built-in roles: %s", got)
	}
	spec := map[string]any{
		"enabled": true, "signIn": map[string]any{"restricted": false, "logins": []string{}},
		"admins": []string{"someone"}, "roles": []any{}, "teams": []any{},
	}
	if got := callErr(t, cs, "set_access", map[string]any{"policy": spec}); !strings.Contains(got, "admins") {
		t.Fatalf("a policy without its writer among the admins: %s", got)
	}
	spec["enabled"] = false
	call(t, cs, "set_access", map[string]any{"policy": spec})
	if !fake.Saw("SetAccess off") {
		t.Fatal("turning the policy off did not reach the backend")
	}
}
