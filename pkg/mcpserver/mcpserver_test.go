package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aenix-io/aeman/pkg/board"
	"github.com/aenix-io/aeman/pkg/boardservice"
	"github.com/aenix-io/aeman/pkg/boardservice/boardservicetest"
)

// connect builds an in-memory MCP client session against an aeman MCP server
// whose board backend is the given fake, so the tools exercise the real
// boardservice logic without touching GitHub.
func connect(t *testing.T, cfg Config, backend boardservice.Backend) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	h := &server{cfg: cfg}
	h.newBackend = func(context.Context) (boardservice.Backend, error) { return backend, nil }
	srv := h.mcpServer()

	t1, t2 := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, t1, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0"}, nil)
	cs, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// toolDescription is what an AGENT is told about a tool: the description the
// server advertises over the wire, read the way a client reads it.
func toolDescription(t *testing.T, name string) string {
	t.Helper()
	cs := connect(t, Config{}, boardservicetest.New(nil, nil))
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == name {
			return tool.Description
		}
	}
	t.Fatalf("no tool named %q", name)
	return ""
}

func textOf(res *mcp.CallToolResult) string {
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String()
}

// toolSurface is everything an AGENT is told about a tool: its description
// plus the description of every argument, which is where most of the rules
// are actually written (update_card alone has twenty).
func toolSurface(t *testing.T, name string) string {
	t.Helper()
	cs := connect(t, Config{}, boardservicetest.New(nil, nil))
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	for _, tool := range tools.Tools {
		if tool.Name != name {
			continue
		}
		schema, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("marshal %s schema: %v", name, err)
		}
		return tool.Description + " " + string(schema)
	}
	t.Fatalf("no tool named %q", name)
	return ""
}

// call invokes a tool and fails the test on a transport or tool error.
func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool %s: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("%s error: %s", name, textOf(res))
	}
	return res
}

// callErr invokes a tool and requires a tool error, returning its text.
func callErr(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool %s: %v", name, err)
	}
	if !res.IsError {
		t.Fatalf("%s: expected a tool error, got %s", name, textOf(res))
	}
	return textOf(res)
}

func TestMCPListsTools(t *testing.T) {
	cs := connect(t, Config{Board: "acme"}, boardservicetest.New(nil, nil))
	names := map[string]bool{}
	for tool, err := range cs.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatalf("list tools: %v", err)
		}
		names[tool.Name] = true
	}
	want := []string{
		"get_board", "list_cards", "get_card", "create_card", "update_card",
		"delete_card", "remove_card", "move_card", "defer_card", "in_progress",
		// The ordering model (docs/design/ordering.md, Q6).
		"reorder_in_epic",
		"send_to_review", "remove_reviewer", "carry_over",
		"list_links", "list_log", "list_notes", "add_note", "edit_note", "delete_note",
		"rename_team",
		"reopen_card",
		"set_capacity", "set_team_capacity",
		// The gestures and reads the boards have and the tool set did not.
		"finished_earlier", "list_sprints",
		"list_day_logs", "reorder_teams", "delete_team",
		"set_sprint_state",
		// The Strategy board's "whose is this" (H10), and the Backlog's take (K11).
		"own_card", "take_card",
		// The Strategy board's status menu (K16).
		"unassign_work",
		// The customer roster (docs/design/ownership.md, O9).
		"add_customer", "rename_customer", "reorder_customers", "delete_customer",
	}
	for _, w := range want {
		if !names[w] {
			t.Errorf("missing tool %q", w)
		}
	}
	if len(names) != len(want) {
		t.Errorf("tool count = %d, want %d (%v)", len(names), len(want), names)
	}
}

// The Project board is gone (H15): its tools, its view and its listing flag
// are no part of the surface, and an agent that still asks for them is told
// so rather than answered with an empty board.
func TestMCPHasNoProjectBoard(t *testing.T) {
	cs := connect(t, Config{Board: "acme"}, boardservicetest.New(nil, nil))
	for tool, err := range cs.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatalf("list tools: %v", err)
		}
		for _, gone := range []string{"project", "scope", "deadline"} {
			if strings.Contains(tool.Name, gone) {
				t.Errorf("tool %q survives the Project board", tool.Name)
			}
		}
		raw, _ := json.Marshal(tool.InputSchema)
		for _, gone := range []string{`"projectCards"`, `"project"`, `"scope"`} {
			if strings.Contains(string(raw), gone) {
				t.Errorf("tool %q still takes %s", tool.Name, gone)
			}
		}
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_cards", Arguments: map[string]any{"view": "project"}})
	if err == nil && !res.IsError {
		t.Fatalf("view=project still lists: %s", textOf(res))
	}
}

func TestMCPGetBoard(t *testing.T) {
	fake := boardservicetest.New(nil, map[string]board.SprintState{
		"alpha": {Current: "2026-07-01"},
	})
	cs := connect(t, Config{Board: "acme"}, fake)
	res := call(t, cs, "get_board", nil)
	if !strings.Contains(textOf(res), `"alpha"`) {
		t.Fatalf("board missing team roster: %s", textOf(res))
	}
}

func TestMCPListCardsTeamView(t *testing.T) {
	today := board.TodayIso()
	fake := boardservicetest.New([]board.Card{
		{ItemID: "c1", Team: "alpha", StartDate: today, SprintStart: today},
		{ItemID: "c2", Team: "beta", StartDate: today, SprintStart: today},
	}, nil)
	cs := connect(t, Config{Board: "acme"}, fake)
	res := call(t, cs, "list_cards", map[string]any{"view": "team", "team": "alpha"})
	if !strings.Contains(textOf(res), "c1") || strings.Contains(textOf(res), "c2") {
		t.Fatalf("team view should hold exactly c1: %s", textOf(res))
	}
}

func TestMCPListCardsZoneFilterIsSemantic(t *testing.T) {
	fake := boardservicetest.New([]board.Card{
		{ItemID: "c1", Zone: board.ZoneRed},
		{ItemID: "c2", Zone: board.ZoneGray},
	}, nil)
	cs := connect(t, Config{Board: "acme"}, fake)
	res := call(t, cs, "list_cards", map[string]any{"view": "all", "zone": "urgent"})
	if !strings.Contains(textOf(res), "c1") || strings.Contains(textOf(res), "c2") {
		t.Fatalf("zone=urgent should hold exactly c1: %s", textOf(res))
	}
	if msg := callErr(t, cs, "list_cards", map[string]any{"zone": "red"}); !strings.Contains(msg, "unknown zone") {
		t.Fatalf("colour zones must be rejected: %s", msg)
	}
	// A board nobody has, said as such — the same sentinel every door answers
	// with, so an agent reads one message wherever it asked.
	if msg := callErr(t, cs, "list_cards", map[string]any{"view": "nope"}); !strings.Contains(msg, "no such board") {
		t.Fatalf("a board nobody has must be rejected: %s", msg)
	}
}

func TestMCPGetCard(t *testing.T) {
	fake := boardservicetest.New([]board.Card{{ItemID: "c1", Title: "x", Zone: board.ZoneRed}}, nil)
	cs := connect(t, Config{Board: "acme"}, fake)
	res := call(t, cs, "get_card", map[string]any{"uid": "c1"})
	if !strings.Contains(textOf(res), `"urgent"`) {
		t.Fatalf("card zone should be semantic: %s", textOf(res))
	}
	if msg := callErr(t, cs, "get_card", map[string]any{"uid": "ghost"}); !strings.Contains(msg, "card not found") {
		t.Fatalf("missing card should error: %s", msg)
	}
}

func TestMCPCreateCard(t *testing.T) {
	fake := boardservicetest.New(nil, nil)
	cs := connect(t, Config{Board: "acme"}, fake)
	// Typed into the team's grid: urgent is the plan speaking, and the Me
	// board adds as unplanned and nothing else (boardservice.addsUnplanned).
	res := call(t, cs, "create_card", map[string]any{"view": "team", "team": "alpha", "title": "Hello", "zone": "urgent"})
	if len(fake.Creates()) != 1 || fake.Creates()[0].Title != "Hello" {
		t.Fatalf("creates = %+v", fake.Creates())
	}
	if fake.Creates()[0].Zone != board.ZoneRed {
		t.Fatalf("semantic zone should map to the domain key, got %q", fake.Creates()[0].Zone)
	}
	if !strings.Contains(textOf(res), `"Card"`) {
		t.Fatalf("create should return the Card resource: %s", textOf(res))
	}
}

// An agent inserts a card INTO a backlog the way a person does with the "+"
// between two cards: one create naming its place.
func TestMCPCreateCardTakesItsPlaceInABacklog(t *testing.T) {
	fake := boardservicetest.New([]board.Card{
		{ItemID: "a", Title: "first", Team: "alpha", Parked: true},
		{ItemID: "b", Title: "second", Team: "alpha", Parked: true},
	}, nil)
	cs := connect(t, Config{Board: "acme"}, fake)
	res := call(t, cs, "create_card", map[string]any{"view": "backlog", "team": "alpha", "title": "between", "before": "b"})
	var made struct {
		Metadata struct {
			UID string `json:"uid"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal([]byte(textOf(res)), &made); err != nil {
		t.Fatal(err)
	}
	if !fake.Saw("MoveCard " + made.Metadata.UID + " after=a") {
		t.Fatalf("before «second» is right after «first»: %s", textOf(res))
	}
}

// And into a Team cell the same way: the person and band are the cell's,
// the place is the gap's.
func TestMCPCreateCardTakesItsPlaceInATeamCell(t *testing.T) {
	today := board.TodayIso()
	fake := boardservicetest.New([]board.Card{
		{ItemID: "a", Title: "first", Team: "alpha", Assignees: []string{"bob"}, StartDate: today, Day: today, SprintStart: today},
	}, map[string]board.SprintState{"alpha": {Current: today, ItemID: "s1"}})
	cs := connect(t, Config{Board: "acme"}, fake)
	res := call(t, cs, "create_card", map[string]any{"view": "team", "team": "alpha", "assignee": "bob", "zone": "planned", "title": "next", "after": "a"})
	var made struct {
		Metadata struct {
			UID string `json:"uid"`
		} `json:"metadata"`
		Spec struct {
			Zone string `json:"zone"`
		} `json:"spec"`
	}
	if err := json.Unmarshal([]byte(textOf(res)), &made); err != nil {
		t.Fatal(err)
	}
	if made.Spec.Zone != "planned" || !fake.Saw("MoveCard "+made.Metadata.UID+" after=a") {
		t.Fatalf("born planned, right after «first»: %s", textOf(res))
	}
}

func TestMCPUpdateCardPatchesOnlyProvidedFields(t *testing.T) {
	fake := boardservicetest.New([]board.Card{{ItemID: "c1", Title: "x", Assignees: []string{"kvaps"}}}, nil)
	cs := connect(t, Config{Board: "acme"}, fake)
	res := call(t, cs, "update_card", map[string]any{"uid": "c1", "progress": 40})
	if !fake.Saw("SetProgress c1 40") {
		t.Fatalf("progress not applied")
	}
	for _, untouched := range []string{"RenameCard", "SetAssignee", "SetTeam", "SetZone", "SetStage", "SetStart", "SetDay"} {
		if fake.Count(untouched) != 0 {
			t.Fatalf("%s must not run on a progress-only patch", untouched)
		}
	}
	if !strings.Contains(textOf(res), `"progress":40`) {
		t.Fatalf("update should return the patched Card: %s", textOf(res))
	}
}

func TestMCPUpdateCardEmptyStringClears(t *testing.T) {
	fake := boardservicetest.New([]board.Card{{ItemID: "c1", Title: "x", Assignees: []string{"kvaps"}}}, nil)
	cs := connect(t, Config{Board: "acme"}, fake)
	call(t, cs, "update_card", map[string]any{"uid": "c1", "title": "y", "assignee": ""})
	if !fake.Saw("RenameCard c1") || fake.Card("c1").Title != "y" {
		t.Fatalf("rename not applied: %+v", fake.Card("c1"))
	}
	if !fake.Saw("SetAssignee c1 ") || len(fake.Card("c1").Assignees) != 0 {
		t.Fatalf("empty assignee should unassign: %+v", fake.Card("c1"))
	}
}

func TestMCPUpdateCardDates(t *testing.T) {
	fake := boardservicetest.New([]board.Card{{ItemID: "c1", StartDate: "2026-07-01", Day: "2026-07-05"}}, nil)
	cs := connect(t, Config{Board: "acme"}, fake)
	// start alone: calendar semantics, the current end is kept.
	call(t, cs, "update_card", map[string]any{"uid": "c1", "start": "2026-07-02"})
	if !fake.Saw("SetStart c1 2026-07-02") || !fake.Saw("SetDay c1 2026-07-05") || !fake.Saw("SetSprintStart c1 2026-07-02") {
		t.Fatalf("start-only patch should relocate keeping the end")
	}
	// end alone: only the due day moves.
	call(t, cs, "update_card", map[string]any{"uid": "c1", "end": "2026-07-09"})
	if !fake.Saw("SetDay c1 2026-07-09") || fake.Count("SetStart") != 1 {
		t.Fatalf("end-only patch must not touch start")
	}
	// sprint alone: only the membership moves.
	call(t, cs, "update_card", map[string]any{"uid": "c1", "sprint": "2026-06-30"})
	if !fake.Saw("SetSprintStart c1 2026-06-30") || fake.Count("SetStart") != 1 || fake.Count("SetDay") != 2 {
		t.Fatalf("sprint-only patch must not touch the calendar dates")
	}
}

func TestMCPUpdateCardReviewOf(t *testing.T) {
	fake := boardservicetest.New([]board.Card{{ItemID: "c1"}, {ItemID: "c2"}}, nil)
	cs := connect(t, Config{Board: "acme"}, fake)
	call(t, cs, "update_card", map[string]any{"uid": "c2", "reviewOf": "c1"})
	if !fake.Saw("SetReviewOf c2 c1") || fake.Card("c2").ReviewOf != "c1" {
		t.Fatalf("reviewOf not applied: %+v", fake.Card("c2"))
	}
}

func TestMCPDeleteCardCascades(t *testing.T) {
	fake := boardservicetest.New([]board.Card{
		{ItemID: "orig", Title: "x"},
		{ItemID: "rev", ReviewOf: "orig"},
	}, nil)
	cs := connect(t, Config{Board: "acme"}, fake)
	call(t, cs, "delete_card", map[string]any{"uid": "orig"})
	if fake.Card("orig") != nil || fake.Card("rev") != nil {
		t.Fatalf("both cards should be gone")
	}
	if fake.Count("DeleteCard") != 2 {
		t.Fatalf("want 2 deletes, got %d", fake.Count("DeleteCard"))
	}
}

func TestMCPRemoveCard(t *testing.T) {
	// remove_card with intent=unassign puts the card back in its team's
	// backlog (K3) — whatever it carries; deleting deliberately is
	// delete_card's job.
	fake := boardservicetest.New([]board.Card{{ItemID: "c1", Team: "alpha", Progress: 40,
		SprintStart: "2026-08-28", StartDate: "2026-08-28"}}, nil)
	cs := connect(t, Config{Board: "acme"}, fake)
	call(t, cs, "remove_card", map[string]any{"uid": "c1", "intent": "unassign"})
	c := fake.Card("c1")
	if c == nil {
		t.Fatalf("unassign must not delete the card")
	}
	if !c.Parked || c.SprintStart != "" || c.StartDate != "" {
		t.Fatalf("it is parked in its backlog, out of work: %+v", c)
	}
	// Asked nothing, a card that is nowhere else — no column — was only in
	// the working area, and removing it from there is deletion; what it
	// carries is the caller's to ask about first.
	fake2 := boardservicetest.New([]board.Card{{ItemID: "c2", Progress: 40}}, nil)
	cs2 := connect(t, Config{Board: "acme"}, fake2)
	call(t, cs2, "remove_card", map[string]any{"uid": "c2"})
	if fake2.Card("c2") != nil {
		t.Fatal("a card with nowhere else to be is deleted by remove_card")
	}
}

func TestMCPSendToReview(t *testing.T) {
	today := board.TodayIso()
	fake := boardservicetest.New([]board.Card{
		{ItemID: "orig", Title: "x", Team: "alpha", StartDate: today, SprintStart: today},
	}, map[string]board.SprintState{"alpha": {Current: today}})
	cs := connect(t, Config{Board: "acme"}, fake)
	res := call(t, cs, "send_to_review", map[string]any{"uid": "orig", "reviewer": "bob"})
	if len(fake.Creates()) != 1 || fake.Creates()[0].ReviewOf != "orig" || fake.Creates()[0].Assignee != "bob" {
		t.Fatalf("creates = %+v", fake.Creates())
	}
	if !strings.Contains(textOf(res), "review: x") {
		t.Fatalf("should return the review card: %s", textOf(res))
	}
	if fake.Card("orig").Stage != board.StageReview {
		t.Fatalf("original should be on review, got %q", fake.Card("orig").Stage)
	}
}

func TestMCPCarryOverDryRun(t *testing.T) {
	fake := boardservicetest.New([]board.Card{
		{ItemID: "c1", Team: "alpha", SprintStart: "2026-06-25", Progress: 50},
	}, map[string]board.SprintState{"alpha": {Current: "2026-06-25"}})
	cs := connect(t, Config{Board: "acme"}, fake)
	res := call(t, cs, "carry_over", map[string]any{"team": "alpha", "dryRun": true})
	if !strings.Contains(textOf(res), `"carried":1`) {
		t.Fatalf("dry run should report the count: %s", textOf(res))
	}
	if fake.Count("SetSprintState") != 0 || fake.Count("SetSprintStart") != 0 {
		t.Fatalf("dry run must not write")
	}
}

func TestMCPNotes(t *testing.T) {
	fake := boardservicetest.New([]board.Card{
		{ItemID: "c1", Notes: []board.Note{{ID: "n1", Body: "hello", Source: "comment"}}},
	}, nil)
	cs := connect(t, Config{Board: "acme"}, fake)
	res := call(t, cs, "list_notes", map[string]any{"uid": "c1"})
	if !strings.Contains(textOf(res), "n1") || !strings.Contains(textOf(res), "hello") {
		t.Fatalf("notes missing: %s", textOf(res))
	}
	call(t, cs, "add_note", map[string]any{"uid": "c1", "text": "yo"})
	if !fake.Saw("AddNote c1 yo") {
		t.Fatalf("note not added")
	}
	call(t, cs, "edit_note", map[string]any{"uid": "c1", "noteId": "n1", "text": "hi"})
	if !fake.Saw("EditNote c1 n1 hi") {
		t.Fatalf("note not edited")
	}
	call(t, cs, "delete_note", map[string]any{"uid": "c1", "noteId": "n1"})
	if !fake.Saw("DeleteNote c1 n1") {
		t.Fatalf("note not deleted")
	}
	if msg := callErr(t, cs, "edit_note", map[string]any{"uid": "c1", "noteId": "ghost", "text": "x"}); !strings.Contains(msg, "note not found") {
		t.Fatalf("missing note should error: %s", msg)
	}
}

func TestMCPMissingBoardConfig(t *testing.T) {
	cs := connect(t, Config{}, boardservicetest.New(nil, nil))
	if msg := callErr(t, cs, "list_cards", nil); !strings.Contains(msg, "board is required") {
		t.Fatalf("expected board-required error, got %s", msg)
	}
}

func TestMCPListDefaultsToMe(t *testing.T) {
	today := board.TodayIso()
	fake := boardservicetest.New([]board.Card{
		{ItemID: "mine", Team: "alpha", Assignees: []string{"bob"}, Progress: 40, SprintStart: today},
		{ItemID: "theirs", Team: "alpha", Assignees: []string{"carol"}, Progress: 40, SprintStart: today},
	}, map[string]board.SprintState{"alpha": {Current: today, ItemID: "s1"}})
	cs := connect(t, Config{Board: "acme", ResolveLogin: func(context.Context) (string, error) { return "bob", nil }}, fake)
	// No view → the caller's own Me board.
	res := call(t, cs, "list_cards", map[string]any{})
	if !strings.Contains(textOf(res), "mine") || strings.Contains(textOf(res), "theirs") {
		t.Fatalf("default list must be the caller's Me board: %s", textOf(res))
	}
	// view=all lists the whole board.
	all := call(t, cs, "list_cards", map[string]any{"view": "all"})
	if !strings.Contains(textOf(all), "mine") || !strings.Contains(textOf(all), "theirs") {
		t.Fatalf("view=all must list the whole board: %s", textOf(all))
	}
}

// list_cards mirrors the board's row view: light rows by default (no bodies),
// a title substring resolves a mentioned card to its uid in one call, and
// full=true remains for genuine bulk reads. get_card stays the detail pane.
func TestMCPListCardsRowsAndTitleFilter(t *testing.T) {
	fake := boardservicetest.New([]board.Card{
		{ItemID: "c1", Team: "alpha", Title: "Fix DRBD split-brain", Description: "long body https://github.com/acme/repo/pull/7"},
		{ItemID: "c2", Team: "alpha", Title: "Renew TLS certificates", Description: "another body"},
	}, nil)
	cs := connect(t, Config{Board: "acme"}, fake)

	rows := textOf(call(t, cs, "list_cards", map[string]any{"view": "all"}))
	if strings.Contains(rows, "long body") || strings.Contains(rows, "another body") {
		t.Fatalf("rows must not carry bodies: %s", rows)
	}
	if !strings.Contains(rows, `"links"`) || !strings.Contains(rows, `"pull"`) {
		t.Fatalf("rows must carry the derived link refs: %s", rows)
	}

	filtered := textOf(call(t, cs, "list_cards", map[string]any{"view": "all", "title": "drbd"}))
	if !strings.Contains(filtered, "c1") || strings.Contains(filtered, "c2") {
		t.Fatalf("title filter should keep exactly c1: %s", filtered)
	}

	full := textOf(call(t, cs, "list_cards", map[string]any{"view": "all", "full": true}))
	if !strings.Contains(full, "long body") {
		t.Fatalf("full=true must carry bodies: %s", full)
	}

	card := textOf(call(t, cs, "get_card", map[string]any{"uid": "c1"}))
	if !strings.Contains(card, "long body") {
		t.Fatalf("get_card is the detail pane, body missing: %s", card)
	}
}

// A TOOL DESCRIPTION IS A PROMISE TO AN AGENT, and an agent has no other way
// to learn the rules: it cannot read the board's code or try a gesture to see
// what happens. So a description that names a refusal must name one the
// server actually makes.
//
// create_card promised a 403 for filing work for YOURSELF in a planned zone.
// The service stopped refusing that on 2026-09-03 (S11): the Team and Triage
// grids send the same create, so the guard refused the boards whose whole
// purpose is planning, and it protected nothing anyway — the same card could
// be made unplanned and moved with a zone patch. The description was left
// behind, so an agent creating an urgent card for its own user read its own
// success as a hole in the server and reported it as one.
//
// This test does not read the prose; it holds the two ends together. If the
// refusal comes back, TestAPersonMayPlanTheirOwnWork fails and the sentence
// can return with it.
func TestCreateCardDescribesNoRefusalTheServerDoesNotMake(t *testing.T) {
	desc := toolDescription(t, "create_card")
	for _, gone := range []string{"403", "unplanned work", "refused (403)"} {
		if strings.Contains(desc, gone) {
			t.Errorf("create_card still promises %q; the service has not refused that since S11", gone)
		}
	}
	// remove_card's own refusal IS still made (ErrNotYoursToRemove), so its
	// description keeps saying so — the check above must not be read as "no
	// tool may mention a refusal".
	if !strings.Contains(toolDescription(t, "remove_card"), "403") {
		t.Error("remove_card stopped naming the refusal the service still makes")
	}
}

// Descriptions that told an agent something the service does not do. An agent
// cannot try a gesture to see what happens — the description IS the rule for
// it — so each of these sent it into a wrong move.
func TestDescriptionsMatchWhatTheServiceDoes(t *testing.T) {
	// The rules that used to live in the browser are the service's now, so an
	// agent meets them too — and a description that does not name them turns
	// a rule into a surprise. Each is read off the ARGUMENT it belongs to:
	// update_card is one tool with twenty of them.
	update := toolSurface(t, "update_card")
	for _, want := range []struct{ rule, needle string }{
		// The backlog refuses a review card and a subtask (G66).
		{"the backlog refuses a card with no place of its own", "a place of its own to be parked in"},
		// And a task leaves its backlog by being taken into work (K1, K4).
		{"unparking is taking a task into work", "TAKEN INTO WORK"},
		// And a review card takes neither review nor recurrent.
		{"a review card cannot be reviewed or made recurrent", "review of a review"},
	} {
		if !strings.Contains(update, want.needle) {
			t.Errorf("update_card does not say %s (%q)", want.rule, want.needle)
		}
	}
}

// WHAT THE BOARDS CAN DO, AN AGENT CAN DO (ADR 0002). An audit of the live
// tool set against the SPA found ten gestures a person makes with a mouse and
// no agent could make at all — and the pattern was not oversight but drift:
// each was added to a board and never to the tool set beside it.
func TestTheToolSetHoldsWhatTheBoardsDo(t *testing.T) {
	cs := connect(t, Config{Board: "acme"}, boardservicetest.New(nil, nil))
	have := map[string]bool{}
	for tool, err := range cs.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatalf("list tools: %v", err)
		}
		have[tool.Name] = true
	}
	for _, name := range []string{
		// The day boards' own answers.
		"finished_earlier",
		// The Strategy board's: whose is this, and where loose work goes when told.
		"own_card",
		// The Backlog's: I take this into work (K11).
		"take_card",
		// The roster gestures the manage dialogs make.
		"reorder_teams", "delete_team", "set_sprint_state",
		// What a day board reads in one request instead of a log per card.
		"list_day_logs",
		// And when each team's sprint began, which every date rule is
		// reckoned against and no tool answered.
		"list_sprints",
	} {
		if !have[name] {
			t.Errorf("the boards do %s and no tool does", name)
		}
	}
}

// The BOARD is an argument here as it is a path segment over HTTP: an agent
// says which board it is standing on, and the server holds it to it.
func TestAnAgentSaysWhichBoardItIsStandingOn(t *testing.T) {
	today := board.TodayIso()
	fake := boardservicetest.New([]board.Card{
		{ItemID: "mine", Title: "mine", Team: "alpha", Assignees: []string{"kvaps"},
			StartDate: today, Day: today, SprintStart: today},
		{ItemID: "theirs", Title: "theirs", Team: "alpha", Assignees: []string{"carol"},
			StartDate: today, Day: today, SprintStart: today},
	}, map[string]board.SprintState{"alpha": {Current: today, ItemID: "s1"}})
	cs := connect(t, Config{Board: "acme", ResolveLogin: func(context.Context) (string, error) {
		return "kvaps", nil
	}}, fake)

	// Standing on my own board, somebody else's card is not mine to remove.
	if msg := callErr(t, cs, "remove_card", map[string]any{
		"uid": "theirs", "view": "me", "intent": "unassign",
	}); !strings.Contains(msg, "not on the me board") {
		t.Fatalf("removing another person's card from my board = %q", msg)
	}
	// From the board that draws it, the same press lands.
	call(t, cs, "remove_card", map[string]any{"uid": "theirs", "view": "team", "team": "alpha", "intent": "unassign"})
}

// A card typed into a board is that board's kind of card, over MCP too.
func TestAnAgentCreatesIntoABoard(t *testing.T) {
	today := board.TodayIso()
	fake := boardservicetest.New(nil, map[string]board.SprintState{"alpha": {Current: today, ItemID: "s1"}})
	cs := connect(t, Config{Board: "acme", ResolveLogin: func(context.Context) (string, error) {
		return "kvaps", nil
	}}, fake)

	call(t, cs, "create_card", map[string]any{
		"view": "backlog", "title": "someday", "team": "alpha", "zone": "planned",
	})
	b, err := fake.LoadBoard(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	var parked, found bool
	for _, c := range b.Cards {
		if c.Title == "someday" {
			found, parked = true, c.Parked
		}
	}
	if !found || !parked {
		t.Fatalf("a card typed into the drawer: found=%v parked=%v", found, parked)
	}
	// Naming no board files the card on the person the agent is acting for,
	// not in the team's Unassigned column: an engineer who asks for a card
	// means one of their own, and the listing defaults the same way.
	call(t, cs, "create_card", map[string]any{"title": "mine", "team": "alpha"})
	b, err = fake.LoadBoard(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	mine := false
	for _, c := range b.Cards {
		if c.Title == "mine" {
			mine = true
			if len(c.Assignees) != 1 || c.Assignees[0] != "kvaps" {
				t.Fatalf("a card created with no board named = %v, want the caller", c.Assignees)
			}
		}
	}
	if !mine {
		t.Fatal("the card was never created, so the assignee was never checked")
	}

	// And a board refuses the fields it does not own, by name: a card typed
	// into a backlog stands on no day.
	if msg := callErr(t, cs, "create_card", map[string]any{
		"view": "backlog", "title": "later", "team": "alpha", "start": today,
	}); !strings.Contains(msg, "does not take") {
		t.Fatalf("a dated card typed into a backlog = %q", msg)
	}
	// A task has no week (K7): the tools take none, and say so by refusing
	// the argument; the Triage board is no board at all (K9).
	if msg := callErr(t, cs, "create_card", map[string]any{
		"view": "team", "title": "x", "team": "alpha", "week": board.MondayOf(today),
	}); !strings.Contains(msg, "week") {
		t.Fatalf("a create with a week = %q, want it refused naming the week", msg)
	}
	if msg := callErr(t, cs, "create_card", map[string]any{
		"view": "triage", "title": "x", "team": "alpha",
	}); !strings.Contains(msg, "triage") {
		t.Fatalf("a create into the retired Triage board = %q", msg)
	}
}

// A description rides with the create — one card born with its body, instead
// of a create-and-patch pair. With a create-by-URL title the two meet: the
// explicit body takes the field, and the link that title files is KEPT beside
// it (L2), since it is the card's only trace of the item it came from. One
// body past the cap is refused BEFORE the card exists — an agent that sees
// the error and retries must not leave a twin behind.
func TestAnAgentCreatesACardWithItsBody(t *testing.T) {
	fake := boardservicetest.New(nil, nil)
	cs := connect(t, Config{Board: "acme", ResolveLogin: func(context.Context) (string, error) {
		return "kvaps", nil
	}}, fake)

	call(t, cs, "create_card", map[string]any{
		"title": "with body", "description": "see https://example.com/spec",
	})
	b, err := fake.LoadBoard(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range b.Cards {
		if c.Title == "with body" {
			found = true
			if c.Description != "see https://example.com/spec" {
				t.Fatalf("description = %q, want the body the create carried", c.Description)
			}
		}
	}
	if !found {
		t.Fatal("the card was never created, so the body was never checked")
	}

	// Over the cap: refused before anything is created.
	long := strings.Repeat("x", boardservice.MaxDescriptionLen+1)
	before := len(b.Cards)
	if msg := callErr(t, cs, "create_card", map[string]any{
		"title": "too fat", "description": long,
	}); !strings.Contains(msg, "too long") {
		t.Fatalf("an over-cap body = %q", msg)
	}
	b, err = fake.LoadBoard(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Cards) != before {
		t.Fatalf("a refused body still created the card (%d -> %d)", before, len(b.Cards))
	}

	// A bare-URL title files the link as the body; an explicit body takes the
	// field over, but the link is kept — it is the card's only trace of the
	// item it came from (L2).
	call(t, cs, "create_card", map[string]any{
		"title": "https://github.com/acme/repo/issues/7", "description": "triage notes",
	})
	b, err = fake.LoadBoard(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, c := range b.Cards {
		if strings.Contains(c.Title, "acme/repo#7") {
			found = true
			if !strings.Contains(c.Description, "triage notes") ||
				!strings.Contains(c.Description, "https://github.com/acme/repo/issues/7") {
				t.Fatalf("create-by-URL with an explicit body = %q, want the caller's text AND the link", c.Description)
			}
			if len(board.ExtractLinks(c.Description)) == 0 {
				t.Fatalf("the kept link extracts to nothing: %q", c.Description)
			}
		}
	}
	if !found {
		t.Fatal("the create-by-URL card was never created, so its body was never checked")
	}

	// A body that already carries the link is left alone: the link is kept
	// ONCE. The test is a NEIGHBOURING issue number, because a substring
	// check reads .../issues/1 as present in a body that only mentions
	// .../issues/13 and then keeps nothing.
	call(t, cs, "create_card", map[string]any{
		"title":       "https://github.com/acme/repo/issues/1",
		"description": "supersedes https://github.com/acme/repo/issues/13",
	})
	b, err = fake.LoadBoard(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, c := range b.Cards {
		if strings.Contains(c.Title, "acme/repo#1") && !strings.Contains(c.Title, "#13") {
			found = true
			if !strings.Contains(c.Description, "https://github.com/acme/repo/issues/1\n") &&
				!strings.HasSuffix(c.Description, "https://github.com/acme/repo/issues/1") {
				t.Fatalf("a body mentioning a NEIGHBOURING issue lost the card's own link: %q", c.Description)
			}
		}
	}
	if !found {
		t.Fatal("the neighbouring-issue card was never created")
	}
	// And the same link twice is once: a body that already names it is kept
	// as it is.
	call(t, cs, "create_card", map[string]any{
		"title":       "https://github.com/acme/repo/issues/42",
		"description": "already linked: https://github.com/acme/repo/issues/42",
	})
	b, err = fake.LoadBoard(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, c := range b.Cards {
		if strings.Contains(c.Title, "acme/repo#42") {
			found = true
			if n := strings.Count(c.Description, "https://github.com/acme/repo/issues/42"); n != 1 {
				t.Fatalf("the link appears %d times, want once: %q", n, c.Description)
			}
		}
	}
	if !found {
		t.Fatal("the already-linked card was never created")
	}

	// A body that names the item in SHORTHAND names it: the same item written
	// owner/repo#N and as a /pull/ URL is one item, and it is kept once.
	call(t, cs, "create_card", map[string]any{
		"title":       "https://github.com/acme/repo/pull/7",
		"description": "fixes acme/repo#7",
	})
	b, err = fake.LoadBoard(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, c := range b.Cards {
		if strings.Contains(c.Title, "Pull: acme/repo#7") {
			found = true
			if strings.Contains(c.Description, "https://github.com/acme/repo/pull/7") {
				t.Fatalf("a body naming the item in shorthand got the URL too: %q", c.Description)
			}
		}
	}
	if !found {
		t.Fatal("the shorthand card was never created")
	}

	// And CASE is not a different item: GitHub owners and repositories answer
	// to any spelling, so a body naming acme/repo#5 names Acme/Repo#5 too.
	call(t, cs, "create_card", map[string]any{
		"title":       "https://github.com/Acme/Repo/issues/5",
		"description": "fixes acme/repo#5",
	})
	b, err = fake.LoadBoard(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, c := range b.Cards {
		if strings.Contains(c.Title, "Acme/Repo#5") {
			found = true
			if strings.Contains(c.Description, "https://github.com/Acme/Repo/issues/5") {
				t.Fatalf("a body naming the item in another case got the URL too: %q", c.Description)
			}
		}
	}
	if !found {
		t.Fatal("the mixed-case card was never created")
	}

	// The CAP is the link's limit too: a body that leaves no room for it
	// keeps the body whole and drops the link, rather than being refused or
	// truncated — the caller's text is what they asked to store.
	url := "https://github.com/acme/repo/issues/99"
	brim := strings.Repeat("y", boardservice.MaxDescriptionLen-len(url))
	call(t, cs, "create_card", map[string]any{"title": url, "description": brim})
	b, err = fake.LoadBoard(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, c := range b.Cards {
		if strings.Contains(c.Title, "acme/repo#99") {
			found = true
			if c.Description != brim {
				t.Fatalf("a body at the brim = %d runes, want the caller's %d kept whole",
					len([]rune(c.Description)), len([]rune(brim)))
			}
		}
	}
	if !found {
		t.Fatal("the brim-full card was never created")
	}
}

// A description passed with reviewOf is the SHARED body: the review link
// live-syncs it onto the card being reviewed, from the very create (L4).
func TestAnAgentCreatesAReviewCardWithItsBody(t *testing.T) {
	today := board.TodayIso()
	fake := boardservicetest.New([]board.Card{
		{ItemID: "orig", Title: "original", Team: "alpha", StartDate: today, SprintStart: today},
	}, nil)
	cs := connect(t, Config{Board: "acme", ResolveLogin: func(context.Context) (string, error) {
		return "kvaps", nil
	}}, fake)

	call(t, cs, "create_card", map[string]any{
		"title": "review it", "reviewOf": "orig", "description": "shared notes",
	})
	b, err := fake.LoadBoard(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	bodies := map[string]string{}
	for _, c := range b.Cards {
		bodies[c.Title] = c.Description
	}
	if bodies["review it"] != "shared notes" {
		t.Fatalf("the review card's body = %q, want the one the create carried", bodies["review it"])
	}
	if bodies["original"] != "shared notes" {
		t.Fatalf("the reviewed card's body = %q, want the shared one synced onto it", bodies["original"])
	}
}

// The grain of the rule above: the shared body is shared, so a description
// passed with reviewOf would land on the card being reviewed too — and that
// card's own body is NOT the review's to overwrite. Months of notes on a card
// the caller never named must not go in one call: the create is refused
// BEFORE anything exists, with both doors that still work named.
func TestAReviewCardsBodyNeverOverwritesTheReviewedCards(t *testing.T) {
	today := board.TodayIso()
	const own = "the original's own notes, months of them"
	fake := boardservicetest.New([]board.Card{
		{ItemID: "orig", Title: "original", Description: own, Team: "alpha", StartDate: today, SprintStart: today},
	}, nil)
	cs := connect(t, Config{Board: "acme", ResolveLogin: func(context.Context) (string, error) {
		return "kvaps", nil
	}}, fake)

	msg := callErr(t, cs, "create_card", map[string]any{
		"title": "review it", "reviewOf": "orig", "description": "shared notes",
	})
	if !strings.Contains(msg, "update_card") {
		t.Fatalf("the refusal = %q, want the door that still writes a body", msg)
	}
	b, err := fake.LoadBoard(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range b.Cards {
		if c.ItemID == "orig" && c.Description != own {
			t.Fatalf("the reviewed card's body = %q, want it untouched", c.Description)
		}
		if c.Title == "review it" {
			t.Fatal("the refused create still made the review card")
		}
	}

	// The SAME body is not an overwrite: nothing of the original's is lost,
	// so the review card is made and the pair reads alike.
	call(t, cs, "create_card", map[string]any{
		"title": "review it", "reviewOf": "orig", "description": own,
	})
	b, err = fake.LoadBoard(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	made := false
	for _, c := range b.Cards {
		if c.Title == "review it" {
			made = true
		}
		if c.ItemID == "orig" && c.Description != own {
			t.Fatalf("the reviewed card's body = %q, want it unchanged", c.Description)
		}
	}
	if !made {
		t.Fatal("a body identical to the reviewed card's was refused, and it takes nothing away")
	}

	// A guard over somebody's notes that cannot READ them refuses: a reviewOf
	// no card answers to is an error, not permission to write a shared body
	// blind. Without a description there is nothing to share and the create
	// goes through as it always has — the asymmetry is the rule.
	msg = callErr(t, cs, "create_card", map[string]any{
		"title": "review a ghost", "reviewOf": "nope", "description": "shared notes",
	})
	if !strings.Contains(msg, "nope") {
		t.Fatalf("the refusal = %q, want the card it could not read", msg)
	}
	b, err = fake.LoadBoard(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range b.Cards {
		if c.Title == "review a ghost" {
			t.Fatal("a create the guard refused still made the card")
		}
	}
}

// The card is written first and its body second, so the pair can tear: the
// card exists and the text does not. What the caller is told then decides
// whether the board grows a TWIN — a bare failure reads as "nothing was
// created", and the retry is a second create.
func TestABodyThatFailsToLandNamesTheCardItLeftBehind(t *testing.T) {
	fake := boardservicetest.New(nil, nil)
	cs := connect(t, Config{Board: "acme", ResolveLogin: func(context.Context) (string, error) {
		return "kvaps", nil
	}}, fake)
	fake.FailSetDescription(errors.New("the store went away"))

	msg := callErr(t, cs, "create_card", map[string]any{"title": "half made", "description": "notes"})
	if !strings.Contains(msg, "update_card") {
		t.Fatalf("the failure = %q, want the door that still writes the body", msg)
	}
	b, err := fake.LoadBoard(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	made := ""
	for _, c := range b.Cards {
		if c.Title == "half made" {
			made = c.ItemID
		}
	}
	if made == "" {
		t.Fatal("the card was not created, so there was nothing to name")
	}
	if !strings.Contains(msg, made) {
		t.Fatalf("the failure = %q, want the uid %q of the card standing on the board", msg, made)
	}
}

// TAKE over MCP (K11): the agent takes a backlog card as the person it acts
// for — the card becomes theirs on its own team and leaves the backlog — and
// a task already in work is refused.
func TestAnAgentTakesABacklogCardAsItsPerson(t *testing.T) {
	today := board.TodayIso()
	fake := boardservicetest.New([]board.Card{
		{ItemID: "p", Title: "parked", Team: "alpha", Parked: true},
		{ItemID: "w", Title: "in work", Team: "alpha", Assignees: []string{"ann"}, StartDate: today, Day: today, SprintStart: today},
	}, map[string]board.SprintState{"alpha": {Current: today, ItemID: "s1"}})
	cs := connect(t, Config{Board: "acme", ResolveLogin: func(context.Context) (string, error) {
		return "kvaps", nil
	}}, fake)
	call(t, cs, "take_card", map[string]any{"uid": "p", "view": "backlog", "team": "alpha"})
	if got := fake.Card("p"); got == nil || got.Parked || len(got.Assignees) != 1 || got.Assignees[0] != "kvaps" || got.Team != "alpha" {
		t.Fatalf("taken as the agent's person on its own team: %+v", got)
	}
	if msg := callErr(t, cs, "take_card", map[string]any{"uid": "w"}); !strings.Contains(msg, "already in work") {
		t.Fatalf("take on work in hand = %q", msg)
	}
}

// docs/design/ownership.md through MCP (O9, ADR 0002): an agent keeps the
// customer roster, names a plan item's owner and team, a card's customers,
// and filters the Strategy board the way a person does.
func TestMCPOwnership(t *testing.T) {
	fake := boardservicetest.New([]board.Card{
		{ItemID: "epic", Title: "Billing", Type: board.TypeEpic},
		{ItemID: "task1", Title: "Receipts", Parent: "epic", Team: "alpha", Parked: true},
		{ItemID: "other", Title: "Docs", Type: board.TypeEpic},
	}, nil)
	cs := connect(t, Config{Board: "acme"}, fake)
	var cu struct{ ID, Name string }
	if err := json.Unmarshal([]byte(textOf(call(t, cs, "add_customer", map[string]any{"name": "Hidora"}))), &cu); err != nil || cu.ID == "" {
		t.Fatalf("add_customer = %+v %v", cu, err)
	}
	call(t, cs, "update_card", map[string]any{"uid": "epic", "owner": "ann", "customers": []string{cu.ID}})
	if e := fake.Card("epic"); e.Owner != "ann" || len(e.Customers) != 1 {
		t.Fatalf("the epic = %+v", e)
	}
	call(t, cs, "own_card", map[string]any{"uid": "other", "view": "strategy", "person": "bob"})
	if o := fake.Card("other"); o.Owner != "bob" {
		t.Fatalf("own_card on an epic = %+v", o)
	}
	out := textOf(call(t, cs, "list_cards", map[string]any{"view": "strategy", "customer": cu.ID}))
	if !strings.Contains(out, "task1") || strings.Contains(out, `"other"`) {
		t.Fatalf("the strategy for Hidora: %s", out)
	}
	out = textOf(call(t, cs, "list_cards", map[string]any{"view": "strategy", "owner": "bob"}))
	if !strings.Contains(out, `"other"`) || strings.Contains(out, "task1") {
		t.Fatalf("the strategy of bob's plan items: %s", out)
	}
	call(t, cs, "rename_customer", map[string]any{"customer": cu.ID, "name": "Hidora SA"})
	call(t, cs, "delete_customer", map[string]any{"customer": cu.ID})
	if e := fake.Card("epic"); len(e.Customers) != 0 {
		t.Fatalf("delete_customer did not reach the epic: %v", e.Customers)
	}
}

// The Strategy board's badge menu over MCP (K16, ADR 0002): unassign_work takes
// work in hand back to its backlog — on a task, or on every task under a plan
// item — and refuses what it means nothing for. There is no set_priority:
// priorities were removed (2026-11-08).
func TestAnAgentTakesWorkOutOfHand(t *testing.T) {
	today := board.TodayIso()
	fake := boardservicetest.New([]board.Card{
		{ItemID: "e", Title: "epic", Type: board.TypeEpic, Team: "alpha"},
		{ItemID: "p", Title: "parked", Parent: "e", Parked: true},
		{ItemID: "w", Title: "in work", Parent: "e", Team: "alpha", Assignees: []string{"ann"}, StartDate: today, Day: today, SprintStart: today},
	}, map[string]board.SprintState{"alpha": {Current: today, ItemID: "s1"}})
	cs := connect(t, Config{Board: "acme"}, fake)
	for tool, err := range cs.Tools(t.Context(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(tool.Name, "priority") {
			t.Fatalf("tool %q survives the removal of priorities", tool.Name)
		}
	}
	call(t, cs, "unassign_work", map[string]any{"uid": "e", "dry_run": true})
	if fake.Card("w").Parked {
		t.Fatal("a dry run takes nothing out of work")
	}
	call(t, cs, "unassign_work", map[string]any{"uid": "e"})
	if got := fake.Card("w"); !got.Parked || len(got.Assignees) != 0 {
		t.Fatalf("unassign_work on the epic parks its work in hand: %+v", got)
	}
	if msg := callErr(t, cs, "unassign_work", map[string]any{"uid": "p"}); !strings.Contains(msg, "not in work") {
		t.Fatalf("unassign_work on parked work = %q", msg)
	}
	// uids names exactly the tasks to act on; one it cannot reach changes nothing.
	if msg := callErr(t, cs, "unassign_work", map[string]any{"uid": "e", "uids": []string{"p"}}); !strings.Contains(msg, "not one the gesture reaches") {
		t.Fatalf("unassign_work naming a parked task = %q", msg)
	}
}

// O14 — list_cards takes the Strategy board's status filter like the HTTP listing
// (ADR 0002): status=in-progress,backlog hides the finished work, and a
// status the board does not have is refused, not read as no filter.
func TestMCPListCardsStrategyByStatus(t *testing.T) {
	today := board.TodayIso()
	fake := boardservicetest.New([]board.Card{
		{ItemID: "epic", Title: "Billing", Type: board.TypeEpic},
		{ItemID: "work", Title: "Receipts", Parent: "epic", Team: "alpha", SprintStart: today, StartDate: today},
		{ItemID: "fin", Title: "Refunds", Parent: "epic", Team: "alpha", Progress: 100, StartDate: today},
		// Empty, waiting for the billing epic.
		{ItemID: "client", Title: "Acme rollout", Type: board.TypeEpic, DependsOn: []string{"epic"}},
		// Every task finished.
		{ItemID: "old", Title: "Old", Type: board.TypeEpic},
		{ItemID: "oldt", Title: "Old task", Parent: "old", Team: "alpha", Progress: 100, StartDate: today},
	}, nil)
	cs := connect(t, Config{Board: "acme"}, fake)
	got := textOf(call(t, cs, "list_cards", map[string]any{"view": "strategy", "status": "in-progress,backlog"}))
	if !listed(got, "work") || listed(got, "fin") || listed(got, "client") {
		t.Fatalf("in progress and backlog: %s", got)
	}
	// Hide done is every value but done: the empty waiting epic stays, the
	// finished one goes.
	got = textOf(call(t, cs, "list_cards", map[string]any{"view": "strategy", "status": "in-progress,backlog,locked,no-items"}))
	if !listed(got, "work") || !listed(got, "client") || listed(got, "fin") ||
		listed(got, "old") || listed(got, "oldt") {
		t.Fatalf("hide done: %s", got)
	}
	got = textOf(call(t, cs, "list_cards", map[string]any{"view": "strategy", "status": "locked"}))
	if !listed(got, "client") || listed(got, "work") {
		t.Fatalf("locked: %s", got)
	}
	surface := toolSurface(t, "list_cards")
	for _, want := range []string{"locked", "no-items"} {
		if !strings.Contains(surface, want) {
			t.Errorf("list_cards does not offer status %q", want)
		}
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_cards",
		Arguments: map[string]any{"view": "strategy", "status": "todo"}})
	if err == nil && !res.IsError {
		t.Fatalf("an unknown status was read: %s", textOf(res))
	}
}

// listed reports a card a list_cards answer holds as an item (not one it
// names in another card's status).
func listed(got, uid string) bool {
	return strings.Contains(got, `"metadata":{"uid":"`+uid+`"}`)
}

// N7 — update_card takes the dependency list as the PATCH does (ADR 0002),
// and says what it does: the lock and the customers that follow.
func TestMCPUpdateCardSetsWhatACardWaitsFor(t *testing.T) {
	fake := boardservicetest.New([]board.Card{
		{ItemID: "db", Title: "DB", Team: "alpha", Parked: true},
		{ItemID: "api", Title: "API", Team: "alpha", Parked: true},
	}, nil)
	cs := connect(t, Config{Board: "acme"}, fake)
	call(t, cs, "update_card", map[string]any{"uid": "api", "dependsOn": []string{"db"}})
	if got := fake.Card("api").DependsOn; len(got) != 1 || got[0] != "db" {
		t.Fatalf("dependsOn = %v", got)
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "update_card",
		Arguments: map[string]any{"uid": "db", "dependsOn": []string{"api"}}})
	if err == nil && !res.IsError {
		t.Fatal("a cycle was accepted")
	}
	surface := toolSurface(t, "update_card")
	for _, want := range []string{"LOCKED", "dependentCustomers", "dependencyCycle", "dependencyTarget"} {
		if !strings.Contains(surface, want) {
			t.Errorf("update_card does not say %q", want)
		}
	}
}

// The Strategy board is listed by its name; the old `roadmap` is refused as
// any unknown view, and no tool speaks of the Roadmap any more.
func TestMCPListCardsStrategyAndRefusesTheOldName(t *testing.T) {
	today := board.TodayIso()
	fake := boardservicetest.New([]board.Card{
		{ItemID: "epic", Title: "Billing", Type: board.TypeEpic},
		{ItemID: "work", Title: "Receipts", Parent: "epic", Team: "alpha", SprintStart: today, StartDate: today},
		{ItemID: "loose", Title: "Elsewhere", Team: "alpha", Progress: 100},
	}, nil)
	cs := connect(t, Config{Board: "acme"}, fake)
	strategy := textOf(call(t, cs, "list_cards", map[string]any{"view": "strategy"}))
	if !listed(strategy, "work") || !listed(strategy, "epic") || listed(strategy, "loose") {
		t.Fatalf("strategy: %s", strategy)
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_cards", Arguments: map[string]any{"view": "roadmap"}})
	if err == nil && !res.IsError {
		t.Fatalf("view=roadmap still lists: %s", textOf(res))
	}
	for _, tool := range []string{"list_cards", "create_card", "own_card", "remove_card"} {
		if d := toolSurface(t, tool); strings.Contains(d, "Roadmap") || strings.Contains(d, "roadmap") {
			t.Errorf("%s still speaks of the Roadmap", tool)
		}
	}
}

// "We are on <initiative>" (ADR 0002): list_cards narrows any board to what
// stands under a plan item, and reads it by plan item as the boards' Plans
// do; the tool says when to use it.
func TestMCPListCardsUnderAPlanItemInPlans(t *testing.T) {
	today := board.TodayIso()
	fake := boardservicetest.New([]board.Card{
		{ItemID: "i", Type: board.TypeInitiative, Title: "Bugs"},
		{ItemID: "e", Type: board.TypeEpic, Parent: "i", Title: "Backups"},
		{ItemID: "t1", Parent: "e", Assignees: []string{"bob"}, StartDate: today, SprintStart: today},
		{ItemID: "x", Assignees: []string{"bob"}, StartDate: today, SprintStart: today},
	}, map[string]board.SprintState{"": {Current: today}})
	cs := connect(t, Config{Board: "acme"}, fake)
	got := textOf(call(t, cs, "list_cards", map[string]any{"view": "me", "user": "bob", "under": "i", "group": "plans"}))
	if !listed(got, "t1") || listed(got, "x") || !strings.Contains(got, `"groups":[{"cards":["t1"],"plan":{"title":"Backups","type":"epic","uid":"e"}`) {
		t.Fatalf("under=i in plans: %s", got)
	}
	surface := toolSurface(t, "list_cards")
	for _, want := range []string{"under=<uid>", "group=plans"} {
		if !strings.Contains(surface, want) {
			t.Errorf("list_cards does not say %q", want)
		}
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_cards",
		Arguments: map[string]any{"group": "tree"}})
	if err == nil && !res.IsError {
		t.Fatalf("an unknown group was read: %s", textOf(res))
	}
}

// An agent finishing a review must know what closes it (R4): the REVIEW card
// done — or at 100 — takes the reviewed card off review and hands the work
// back to its assignee. Without being told, an agent marked the reviewed task
// done itself, or left the review card open while waiting for fixes.
func TestMCPSaysHowAReviewIsFinished(t *testing.T) {
	for _, tool := range []string{"send_to_review", "update_card"} {
		surface := toolSurface(t, tool)
		for _, want := range []string{"review card", "done", "100", "hands the work back"} {
			if !strings.Contains(surface, want) {
				t.Errorf("%s does not say %q", tool, want)
			}
		}
	}
}

// How an agent asks for a review (R10): stage=review with nobody named is the
// default — the review card lands in the team's backlog for whoever takes it;
// send_to_review only when a reviewer was named; never the agent's own person
// or the task's assignee. Agents left to guess sent reviews to themselves or
// picked a reviewer nobody asked for.
func TestMCPSaysHowToAskForAReview(t *testing.T) {
	stage := toolSurface(t, "update_card")
	for _, want := range []string{"DEFAULT way to ask for a review", "team's backlog", "unless you were asked to name"} {
		if !strings.Contains(stage, want) {
			t.Errorf("update_card does not say %q", want)
		}
	}
	send := toolSurface(t, "send_to_review")
	for _, want := range []string{"ONLY when", "named", "stage=review", "never yourself"} {
		if !strings.Contains(send, want) {
			t.Errorf("send_to_review does not say %q", want)
		}
	}
}

// "Make a card" with nothing else said is the person's own card for today,
// unplanned, on their Me board (C1): the server already defaults so, and the
// tool tells the agent to leave view and zone alone rather than choosing the
// team's grid or a band nobody asked for.
func TestMCPCreateCardDefaultsToMeUnplanned(t *testing.T) {
	surface := toolSurface(t, "create_card")
	for _, want := range []string{"UNLESS the user said otherwise", "pass neither view nor zone", "unplanned (yellow)",
		// C2: a task or a PR belongs to the card it is part of, if there is one.
		"look for an EXISTING card first", "add it to that card",
		// C2: a top-level card is the business problem, a PR is not one.
		"BUSINESS problem or feature", "put the PR links in its description", "reviewed one by one"} {
		if !strings.Contains(surface, want) {
			t.Errorf("create_card does not say %q", want)
		}
	}
}

// H16 — an agent marks a plan item nothing is under done the way it marks a
// task (update_card progress=100) and takes the mark off with reopen_card,
// and both tools say so.
func TestMCPMarksAnEmptyPlanItemDoneAndReopensIt(t *testing.T) {
	fake := boardservicetest.New([]board.Card{
		{ItemID: "e", Title: "Docs", Type: board.TypeEpic},
	}, nil)
	cs := connect(t, Config{Board: "acme"}, fake)
	call(t, cs, "update_card", map[string]any{"uid": "e", "progress": 100})
	if fake.Card("e").DoneAt == "" {
		t.Fatal("progress=100 on an empty epic set no done mark")
	}
	call(t, cs, "reopen_card", map[string]any{"uid": "e"})
	if got := fake.Card("e").DoneAt; got != "" {
		t.Fatalf("reopen_card left the mark %q", got)
	}
	for tool, want := range map[string]string{
		"update_card": "nothing under it is marked done with progress=100",
		"reopen_card": "takes off the done mark",
	} {
		if !strings.Contains(toolSurface(t, tool), want) {
			t.Errorf("%s does not say %q", tool, want)
		}
	}
}
