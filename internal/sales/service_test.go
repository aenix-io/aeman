package sales

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aenix-io/aeman/internal/sales/pipedrive"
	"github.com/aenix-io/aeman/pkg/gitstore"
	model "github.com/aenix-io/aeman/pkg/sales"
)

// fixture is a sales module over a real (bare, on-disk) remote.
type fixture struct {
	remote gitstore.Remote
	store  *Store
	svc    *Service
	pd     *fakePD
}

func bareRemote(t *testing.T) gitstore.Remote {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "sales.git")
	if _, err := git.PlainInit(dir, true); err != nil {
		t.Fatal(err)
	}
	return gitstore.Remote{URL: dir}
}

func openAt(t *testing.T, remote gitstore.Remote) *Store {
	t.Helper()
	st, err := Open(context.Background(), filepath.Join(t.TempDir(), "clone"), remote, gitstore.Options{Committer: gitstore.Identity{Name: "aeman", Email: "aeman@test"}}, nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return st
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{remote: bareRemote(t), pd: &fakePD{}}
	f.store = openAt(t, f.remote)
	f.svc = NewService(f.store, f.pd)
	f.svc.Location = time.UTC
	f.svc.Now = func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) }
	return f
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func str(s string) *string { return &s }

func TestAnEmptyRemoteIsStartedWithDefaultSettings(t *testing.T) {
	f := newFixture(t)
	if got := f.store.Data().Settings.StaleDays; got != 14 {
		t.Fatalf("stale days = %d", got)
	}
	// A second server cloning the same remote reads the same repository.
	if openAt(t, f.remote).Data().Settings.ResearchRules == "" {
		t.Fatal("the settings commit was not pushed")
	}
}

func TestWritesAreCommittedPushedAndReadBackByAnotherClone(t *testing.T) {
	f := newFixture(t)
	co := must[model.Company](t)(f.svc.CreateCompany("tim", CompanyInput{Name: str("Acme GmbH"), Domain: str("https://www.acme.com")}))
	p := must[model.Person](t)(f.svc.CreatePerson("tim", PersonInput{Name: str("Anna Berg"), CompanyID: &co.ID}))
	must[model.Touch](t)(f.svc.LogTouch("tim", TouchInput{Kind: "comment_post", PersonID: p.ID, URL: "https://linkedin.com/feed/1"}))
	if err := f.store.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	d := openAt(t, f.remote).Data()
	if len(d.Companies) != 1 || d.Companies[0].Domain != "acme.com" || len(d.People) != 1 || len(d.Touches) != 1 {
		t.Fatalf("the other clone reads %+v", d)
	}
	tch := d.Touches[0]
	if tch.CompanyID != co.ID || tch.By != "tim" || tch.At != "2026-12-01" {
		t.Fatalf("touch = %+v: it carries the person's company, the actor and today", tch)
	}
}

func TestConcurrentWritersBothLand(t *testing.T) {
	f := newFixture(t)
	other := NewService(openAt(t, f.remote), nil)
	other.Location = time.UTC
	must[model.Company](t)(f.svc.CreateCompany("tim", CompanyInput{Name: str("One")}))
	must[model.Company](t)(other.CreateCompany("kvaps", CompanyInput{Name: str("Two")}))
	if err := f.store.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The second push is rejected, fetched, replayed and pushed again.
	if err := other.store.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(openAt(t, f.remote).Data().Companies); n != 2 {
		t.Fatalf("companies on the remote = %d, want both", n)
	}
	if n := len(other.store.Data().Companies); n != 2 {
		t.Fatalf("the replaying clone reloads what it fetched: %d", n)
	}
}

func TestUnknownKeysSurviveARewrite(t *testing.T) {
	f := newFixture(t)
	co := must[model.Company](t)(f.svc.CreateCompany("tim", CompanyInput{Name: str("Acme")}))
	co.Extra = map[string]any{"crm_score": 42}
	if err := f.store.Apply("tim", "a newer writer", Change{Companies: []model.Company{co}}); err != nil {
		t.Fatal(err)
	}
	must[model.Company](t)(f.svc.UpdateCompany("tim", co.ID, CompanyInput{Notes: str("hello")}))
	if err := f.store.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := openAt(t, f.remote).Data().Companies[0]
	if got.Notes != "hello" || got.Extra["crm_score"] != 42 {
		t.Fatalf("company = %+v", got)
	}
}

func TestDuplicatesAreRefused(t *testing.T) {
	f := newFixture(t)
	must[model.Company](t)(f.svc.CreateCompany("tim", CompanyInput{Name: str("Acme"), Domain: str("acme.com")}))
	_, err := f.svc.CreateCompany("tim", CompanyInput{Name: str("ACME Inc."), Domain: str("other.com")})
	if e, ok := asError(err); !ok || e.Status != http.StatusConflict {
		t.Fatalf("same name with a legal suffix: %v", err)
	}
	must[model.Person](t)(f.svc.CreatePerson("tim", PersonInput{Name: str("A"), LinkedIn: str("https://www.linkedin.com/in/a/")}))
	if _, err := f.svc.CreatePerson("tim", PersonInput{Name: str("A again"), LinkedIn: str("linkedin.com/in/A")}); err == nil {
		t.Fatal("the same LinkedIn profile twice")
	}
}

func TestMovePersonKeepsHistoryAndMakesAlumni(t *testing.T) {
	f := newFixture(t)
	a := must[model.Company](t)(f.svc.CreateCompany("tim", CompanyInput{Name: str("Acme")}))
	b := must[model.Company](t)(f.svc.CreateCompany("tim", CompanyInput{Name: str("Beta")}))
	p := must[model.Person](t)(f.svc.CreatePerson("tim", PersonInput{Name: str("Anna"), Title: str("CTO"), CompanyID: &a.ID}))
	must[model.Touch](t)(f.svc.LogTouch("tim", TouchInput{Kind: "meeting", PersonID: p.ID}))

	gone := must[model.Person](t)(f.svc.MovePerson("tim", p.ID, MoveInput{Employer: "NVIDIA", Title: "Director"}))
	if !gone.Alumni || gone.CompanyID != "" || gone.Employer != "NVIDIA" || gone.Title != "Director" ||
		len(gone.History) != 1 || gone.History[0] != (model.Employment{CompanyID: a.ID, CompanyName: "Acme", Title: "CTO", Until: "2026-12-01"}) {
		t.Fatalf("moved to an untracked company: %+v", gone)
	}
	v := f.svc.View()
	for _, c := range v.Companies {
		if c.ID == a.ID && (c.CanPush || c.PeopleCount != 0) {
			t.Fatalf("Acme lost its only commercial contact: %+v", c)
		}
	}
	back := must[model.Person](t)(f.svc.MovePerson("tim", p.ID, MoveInput{CompanyID: b.ID}))
	if back.Alumni || back.CompanyID != b.ID || len(back.History) != 2 || back.History[1].CompanyName != "NVIDIA" {
		t.Fatalf("joined a tracked company: %+v", back)
	}
}

func TestAddSignalsSkipsDuplicatesAndInvalid(t *testing.T) {
	f := newFixture(t)
	co := must[model.Company](t)(f.svc.CreateCompany("tim", CompanyInput{Name: str("Acme")}))
	in := []SignalInput{
		{CompanyID: co.ID, Category: "news", Title: "Acme exits VMware", URL: "https://news/1", Relevance: 3, At: "2026-11-28"},
		{CompanyID: co.ID, Category: "news", Title: "Same story again", URL: "https://news/1/"},
		{CompanyID: co.ID, Category: "gossip", Title: "Bad category"},
		{CompanyID: "nope", Category: "news", Title: "Unknown company"},
		{CompanyID: co.ID, Category: "appearance", Title: "KubeCon talk", URL: "https://kubecon/1"},
	}
	res := must[SignalResult](t)(f.svc.AddSignals("claude", "agent", in))
	if len(res.Added) != 2 || len(res.Skipped) != 3 {
		t.Fatalf("added %d skipped %v", len(res.Added), res.Skipped)
	}
	if res.Added[1].Format != "talk" || res.Added[0].Source != "agent" {
		t.Fatalf("appearance defaults to a talk, source is kept: %+v", res.Added)
	}
	again := must[SignalResult](t)(f.svc.AddSignals("claude", "agent", in[:1]))
	if len(again.Added) != 0 {
		t.Fatal("re-running a batch must not duplicate")
	}
}

func TestImportCSVDryRunWritesNothing(t *testing.T) {
	f := newFixture(t)
	csv := "First Name,Last Name,Title,Company,Website\nAnna,Berg,CTO,Acme,acme.com\n"
	plan := must[model.ImportPlan](t)(f.svc.ImportCSV("tim", csv, "integrator", 2, true))
	if plan.Created.People != 1 || len(f.store.Data().People) != 0 {
		t.Fatalf("dry run: %+v, people on file %d", plan.Created, len(f.store.Data().People))
	}
	must[model.ImportPlan](t)(f.svc.ImportCSV("tim", csv, "integrator", 2, false))
	d := f.store.Data()
	if len(d.People) != 1 || len(d.Companies) != 1 || d.Companies[0].Segment != model.SegmentIntegrator {
		t.Fatalf("imported %+v", d)
	}
	if _, err := f.svc.ImportCSV("tim", csv, "vip", 0, true); err == nil {
		t.Fatal("an unknown segment is refused")
	}
}

// fakePD records what a push sends to Pipedrive.
type fakePD struct {
	configuredOff bool
	orgs          []string
	persons       []pipedrive.NewPerson
	deals         []pipedrive.NewDeal
	notes         []string
}

func (p *fakePD) Configured() bool        { return !p.configuredOff }
func (p *fakePD) AppURL() string          { return "https://acme.pipedrive.com" }
func (p *fakePD) DealURL(id int64) string { return "https://acme.pipedrive.com/deal/7" }
func (p *fakePD) Pipelines(context.Context) ([]model.PDPipeline, error) {
	return []model.PDPipeline{{ID: 1, Name: "Sales"}}, nil
}
func (p *fakePD) Stages(context.Context) ([]model.PDStage, error) {
	return []model.PDStage{{ID: 10, PipelineID: 1, Name: "Qualified", Order: 1, Probability: 20}}, nil
}
func (p *fakePD) Deals(context.Context) ([]model.PDDeal, error) {
	return []model.PDDeal{{ID: 7, Title: "Acme — Cozystack", Value: 1000, Status: "open", PipelineID: 1, StageID: 10, AddTime: "2026-11-20 10:00:00"}}, nil
}
func (p *fakePD) FindOrCreateOrg(_ context.Context, name string) (int64, error) {
	p.orgs = append(p.orgs, name)
	return 3, nil
}
func (p *fakePD) CreatePerson(_ context.Context, np pipedrive.NewPerson) (int64, error) {
	p.persons = append(p.persons, np)
	return int64(100 + len(p.persons)), nil
}
func (p *fakePD) CreateDeal(_ context.Context, d pipedrive.NewDeal) (int64, error) {
	p.deals = append(p.deals, d)
	return 7, nil
}
func (p *fakePD) AddNote(_ context.Context, _, _ int64, html string) error {
	p.notes = append(p.notes, html)
	return nil
}

func TestPushWaitsForACommercialAnswer(t *testing.T) {
	f := newFixture(t)
	co := must[model.Company](t)(f.svc.CreateCompany("tim", CompanyInput{Name: str("Acme")}))
	anna := must[model.Person](t)(f.svc.CreatePerson("tim", PersonInput{Name: str("Anna"), Email: str("anna@acme.com"), CompanyID: &co.ID}))
	bo := must[model.Person](t)(f.svc.CreatePerson("tim", PersonInput{Name: str("Bo"), CompanyID: &co.ID}))
	must[model.Touch](t)(f.svc.LogTouch("tim", TouchInput{Kind: "replied", PersonID: anna.ID, Note: "interested"}))

	_, err := f.svc.Push(context.Background(), "tim", co.ID, nil)
	if e, ok := asError(err); !ok || e.Code != "notReadyForPipedrive" || len(f.pd.orgs) != 0 {
		t.Fatalf("a reply is not a commercial answer: %v", err)
	}
	must[model.Touch](t)(f.svc.LogTouch("tim", TouchInput{Kind: "meeting", PersonID: anna.ID}))
	f.svc.PipedriveReadOnly = true
	if _, err := f.svc.Push(context.Background(), "tim", co.ID, nil); err == nil || len(f.pd.orgs) != 0 {
		t.Fatalf("a read-only server creates nothing in Pipedrive: %v", err)
	}
	f.svc.PipedriveReadOnly = false
	res := must[PushResult](t)(f.svc.Push(context.Background(), "tim", co.ID, nil))
	if res.DealID != 7 || len(f.pd.persons) != 1 || f.pd.persons[0].Email != "anna@acme.com" || f.pd.deals[0].PersonID != 101 {
		t.Fatalf("pushed %+v persons %+v deals %+v — only Anna answered, and she is the contact", res, f.pd.persons, f.pd.deals)
	}
	if f.pd.deals[0].Title != "Acme — Cozystack" || !strings.Contains(f.pd.notes[0], "interested") {
		t.Fatalf("deal %+v note %q", f.pd.deals[0], f.pd.notes[0])
	}
	if _, err := f.svc.Push(context.Background(), "tim", co.ID, []string{bo.ID}); err == nil {
		t.Fatal("a company is pushed once")
	}
	for _, c := range f.svc.View().Companies {
		if c.ID == co.ID && c.Stage != model.CompanyPipedrive {
			t.Fatalf("stage after the push = %s", c.Stage)
		}
	}
	rep := must[model.Report](t)(f.svc.Report(context.Background(), false))
	if len(rep.FromSales) != 1 || rep.FromSales[0].CompanyID != co.ID {
		t.Fatalf("the report links the deal back: %+v", rep.FromSales)
	}
	f.pd.configuredOff = true
	if _, err := f.svc.Report(context.Background(), true); !errors.Is(err, errNotConfigured) {
		t.Fatalf("not configured: %v", err)
	}
}

func serve(t *testing.T, f *fixture, v Visitor) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	NewHandler(f.svc, func(*http.Request) (Visitor, error) { return v, nil }).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func call(t *testing.T, srv *httptest.Server, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, srv.URL+path, rd)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestHTTPRightsAndShapes(t *testing.T) {
	f := newFixture(t)
	writer := serve(t, f, Visitor{Login: "tim", CanRead: true, CanWrite: true})
	code, co := call(t, writer, "POST", "/api/sales/companies", map[string]any{"name": "Acme", "segment": "dream100"})
	if code != http.StatusCreated || co["id"] == "" {
		t.Fatalf("create: %d %v", code, co)
	}
	code, out := call(t, writer, "POST", "/api/sales/companies", map[string]any{"name": "X", "segmnt": "typo"})
	if code != http.StatusBadRequest || out["code"] != "badJSON" {
		t.Fatalf("an unknown field is refused, not ignored: %d %v", code, out)
	}
	code, st := call(t, writer, "GET", "/api/sales/state", nil)
	if st["signals"] == nil || st["events"] == nil || st["touches"] == nil {
		t.Fatalf("empty lists come as [], never null: %v", st)
	}
	if code != http.StatusOK || st["me"] != "tim" || st["can_write"] != true || st["today"] == nil {
		t.Fatalf("state: %d %v", code, st)
	}
	code, prog := call(t, writer, "GET", "/api/sales/progress?segment=dream100&weeks=4", nil)
	if code != http.StatusOK || len(prog["weeks"].([]any)) != 4 {
		t.Fatalf("progress: %d %v", code, prog)
	}
	if code, _ := call(t, writer, "GET", "/api/sales/progress?segment=vip", nil); code != http.StatusBadRequest {
		t.Fatalf("an unknown segment: %d", code)
	}
	if code, _ := call(t, writer, "GET", "/api/sales/nope", nil); code != http.StatusNotFound {
		t.Fatalf("unknown route: %d", code)
	}

	reader := serve(t, f, Visitor{Login: "ro", CanRead: true})
	if code, _ := call(t, reader, "GET", "/api/sales/state", nil); code != http.StatusOK {
		t.Fatalf("a reader reads: %d", code)
	}
	if code, out := call(t, reader, "POST", "/api/sales/touches", map[string]any{"kind": "like", "company_id": co["id"]}); code != http.StatusForbidden || out["code"] != "readOnly" {
		t.Fatalf("a reader cannot write: %d %v", code, out)
	}
	stranger := serve(t, f, Visitor{Login: "x"})
	if code, out := call(t, stranger, "GET", "/api/sales/state", nil); code != http.StatusForbidden || out["code"] != "noSalesAccess" {
		t.Fatalf("no access: %d %v", code, out)
	}
}

func connectMCP(t *testing.T, f *fixture, v Visitor) *mcp.ClientSession {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "aeman", Version: "test"}, nil)
	AddTools(srv, f.svc, func(context.Context) (Visitor, error) { return v, nil })
	t1, t2 := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(context.Background(), t1, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0"}, nil).Connect(context.Background(), t2, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func callTool(t *testing.T, cs *mcp.ClientSession, name string, args any) (map[string]any, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var out map[string]any
	if res.StructuredContent != nil {
		b, _ := json.Marshal(res.StructuredContent)
		_ = json.Unmarshal(b, &out)
	}
	return out, res.IsError
}

func TestMCPResearchLoop(t *testing.T) {
	f := newFixture(t)
	co := must[model.Company](t)(f.svc.CreateCompany("tim", CompanyInput{Name: str("Acme"), Domain: str("acme.com")}))
	cs := connectMCP(t, f, Visitor{Login: "tim", CanRead: true, CanWrite: true})

	batch, isErr := callTool(t, cs, "sales_research_batch", map[string]any{})
	if isErr || batch["remaining"].(float64) != 1 || !strings.Contains(batch["rules"].(string), "sales_mark_researched") {
		t.Fatalf("batch: %v", batch)
	}
	added, _ := callTool(t, cs, "sales_add_signals", map[string]any{"signals": []map[string]any{
		{"company_id": co.ID, "category": "hiring", "title": "Hiring three SREs", "url": "https://jobs/1", "relevance": 2},
	}})
	if added["added"].(float64) != 1 {
		t.Fatalf("added: %v", added)
	}
	callTool(t, cs, "sales_mark_researched", map[string]any{"companies": []map[string]any{{"company_id": co.ID, "note": "hiring SREs"}}})
	batch, _ = callTool(t, cs, "sales_research_batch", map[string]any{})
	if batch["remaining"].(float64) != 0 {
		t.Fatalf("a researched company leaves today's research: %v", batch)
	}
	today, _ := callTool(t, cs, "sales_today", map[string]any{})
	if len(today["batch"].([]any)) != 1 {
		t.Fatalf("but stays in today's batch, passed: %v", today)
	}

	ro := connectMCP(t, f, Visitor{Login: "ro", CanRead: true})
	if _, isErr := callTool(t, ro, "sales_log_touch", map[string]any{"kind": "like", "company_id": co.ID}); !isErr {
		t.Fatal("a reader's write tool call must fail")
	}
}

func TestWritesDuringPushesAllLand(t *testing.T) {
	f := newFixture(t)
	co := must[model.Company](t)(f.svc.CreateCompany("tim", CompanyInput{Name: str("Acme")}))
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 40; i++ {
			if err := f.store.Sync(context.Background()); err != nil {
				t.Errorf("sync %d: %v", i, err)
				return
			}
		}
	}()
	for i := 0; i < 40; i++ {
		must[model.Touch](t)(f.svc.LogTouch("tim", TouchInput{Kind: "comment_company_post", CompanyID: co.ID}))
	}
	<-done
	if err := f.store.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(openAt(t, f.remote).Data().Touches); n != 40 {
		t.Fatalf("touches on the remote = %d, want 40", n)
	}
}
