package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aenix-io/aeman/internal/forge"
	"github.com/aenix-io/aeman/pkg/extension"
)

// The extensions contract (docs/design/extensions.md), held from aeman's
// side: what a forwarded request carries and what it never does, what the
// visitor sees when the extension is down, and which extensions the header
// offers whom.

const extSecret = "0123456789abcdef0123456789abcdef"

// stubExtension is an extension as aeman sees it: it answers its descriptor
// and the access question, and echoes every other request back.
type stubExtension struct {
	*httptest.Server
	name  string
	up    atomic.Bool
	title atomic.Value // string
	// readers are the logins the access check answers read:true for.
	readersMu sync.Mutex
	readers   map[string]bool

	descriptorCalls atomic.Int32
	accessCalls     atomic.Int32

	mu       sync.Mutex
	last     *http.Request
	lastBody string
	cookie   string // a Set-Cookie to answer with, when set
}

func newStubExtension(t *testing.T, name string) *stubExtension {
	t.Helper()
	x := &stubExtension{name: name, readers: map[string]bool{}}
	x.up.Store(true)
	x.title.Store("Sales")
	x.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case extension.DescriptorPath:
			x.descriptorCalls.Add(1)
			if !x.up.Load() {
				http.Error(w, "down", http.StatusServiceUnavailable)
				return
			}
			writeJSON(w, http.StatusOK, extension.Descriptor{Name: name, Title: x.title.Load().(string), Entry: "/x/" + name + "/"})
			return
		case "/api/x/" + name + "/access":
			x.accessCalls.Add(1)
			id, err := extension.Verify([]byte(extSecret), r.Header.Get(extension.HeaderIdentity), name, time.Now())
			if err != nil {
				http.Error(w, "who are you", http.StatusUnauthorized)
				return
			}
			x.readersMu.Lock()
			read := x.readers[id.Login]
			x.readersMu.Unlock()
			writeJSON(w, http.StatusOK, extension.Access{Read: read})
			return
		}
		body, _ := io.ReadAll(r.Body)
		x.mu.Lock()
		x.last = r.Clone(context.Background())
		x.lastBody = string(body)
		cookie := x.cookie
		x.mu.Unlock()
		if cookie != "" {
			w.Header().Add("Set-Cookie", cookie)
			w.Header().Add("Set-Cookie", "sales_pref=dense; Path=/x/sales/")
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "extension "+name+" "+r.Method+" "+r.URL.RequestURI())
	}))
	t.Cleanup(x.Close)
	return x
}

func (x *stubExtension) allow(login string) {
	x.readersMu.Lock()
	x.readers[login] = true
	x.readersMu.Unlock()
}

func (x *stubExtension) lastRequest(t *testing.T) (*http.Request, string) {
	t.Helper()
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.last == nil {
		t.Fatal("the extension was not reached")
	}
	return x.last, x.lastBody
}

// extEnv is the configuration of one test server's extensions.
type extEnv struct {
	list, hosts, tokens, base string
}

// newExtensionServer builds an OAuth-mode server (unless local) with the
// extensions configured, and returns it with a session cookie for octocat.
func newExtensionServer(t *testing.T, env extEnv, local bool) (*Server, *http.Cookie) {
	t.Helper()
	cfg, err := ParseExtensions(ExtensionsEnv{List: env.list, Secret: extSecret, Hosts: env.hosts, Tokens: env.tokens, BaseURL: env.base})
	if err != nil {
		t.Fatalf("ParseExtensions: %v", err)
	}
	opts := Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Extensions: cfg}
	if !local {
		opts.Auth = &OAuthConfig{ClientID: "gh-client", ClientSecret: "gh-secret", BaseURL: testBaseURL}
	}
	srv, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if local {
		return srv, nil
	}
	srv.people.learnUser(forge.User{Login: "octocat", Name: "The Octocat"})
	srv.auth.mu.Lock()
	srv.auth.sessions["sid-octocat"] = oauthSession{token: "gh-token-octocat", login: "octocat", created: time.Now()}
	srv.auth.mu.Unlock()
	return srv, &http.Cookie{Name: sessionCookie, Value: "sid-octocat"}
}

func serve(srv *Server, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	srv.handler.ServeHTTP(rec, r)
	return rec
}

func visit(srv *Server, cookie *http.Cookie, method, target, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Host = "aeman.test"
	if cookie != nil {
		r.AddCookie(cookie)
	}
	return serve(srv, r)
}

func TestParseExtensions(t *testing.T) {
	cfg, err := ParseExtensions(ExtensionsEnv{
		List:    " sales=http://aeman-sales:8080 , billing=https://billing.internal/base/ ",
		Secret:  extSecret,
		Hosts:   "Sales.Aeman.Example.com=sales",
		Tokens:  "sales",
		BaseURL: "https://aeman.example.com/",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Extensions) != 2 || cfg.Extensions[0].Name != "sales" || cfg.Extensions[1].Name != "billing" {
		t.Fatalf("extensions = %+v, want sales then billing in the order given", cfg.Extensions)
	}
	if !cfg.Extensions[0].ForgeToken || cfg.Extensions[1].ForgeToken {
		t.Fatal("only sales is listed for the forge token")
	}
	if got := cfg.Extensions[1].URL.String(); got != "https://billing.internal/base" {
		t.Fatalf("billing url = %q, the trailing slash trimmed", got)
	}
	if cfg.Hosts["sales.aeman.example.com"] != "sales" {
		t.Fatalf("hosts = %v, want the host lowercased", cfg.Hosts)
	}
	if cfg.BaseURL != "https://aeman.example.com" {
		t.Fatalf("base = %q", cfg.BaseURL)
	}

	none, err := ParseExtensions(ExtensionsEnv{Secret: extSecret})
	if err != nil || none != nil {
		t.Fatalf("no AEMAN_EXTENSIONS = (%v, %v), want no configuration at all", none, err)
	}
}

func TestParseExtensionsRefuses(t *testing.T) {
	ok := ExtensionsEnv{List: "sales=http://s:8080", Secret: extSecret}
	cases := map[string]func(e *ExtensionsEnv){
		"a name with capitals":         func(e *ExtensionsEnv) { e.List = "Sales=http://s:8080" },
		"a name starting with a digit": func(e *ExtensionsEnv) { e.List = "2sales=http://s:8080" },
		"no url":                       func(e *ExtensionsEnv) { e.List = "sales" },
		"a relative url":               func(e *ExtensionsEnv) { e.List = "sales=/sales" },
		"a url of another scheme":      func(e *ExtensionsEnv) { e.List = "sales=ftp://s" },
		"a url with a query":           func(e *ExtensionsEnv) { e.List = "sales=http://s:8080/?a=b" },
		"a name twice":                 func(e *ExtensionsEnv) { e.List = "sales=http://s:8080,sales=http://t:8080" },
		"no secret":                    func(e *ExtensionsEnv) { e.Secret = "" },
		"a short secret":               func(e *ExtensionsEnv) { e.Secret = "short" },
		"a host for nobody":            func(e *ExtensionsEnv) { e.Hosts = "billing.example.com=billing"; e.BaseURL = "https://a.example.com" },
		"a host without a base":        func(e *ExtensionsEnv) { e.Hosts = "sales.example.com=sales" },
		"a malformed host entry":       func(e *ExtensionsEnv) { e.Hosts = "sales.example.com"; e.BaseURL = "https://a.example.com" },
		"a token for nobody":           func(e *ExtensionsEnv) { e.Tokens = "billing" },
		"a base that is no url":        func(e *ExtensionsEnv) { e.Hosts = "sales.example.com=sales"; e.BaseURL = "aeman.example.com" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			e := ok
			mutate(&e)
			if _, err := ParseExtensions(e); err == nil {
				t.Fatal("accepted")
			}
		})
	}
	// The secret, the hosts and the tokens mean nothing without a list:
	// a half-written deployment says so instead of serving nothing quietly.
	if _, err := ParseExtensions(ExtensionsEnv{Secret: extSecret, Tokens: "sales"}); err == nil {
		t.Fatal("tokens without extensions accepted")
	}
}

// Without AEMAN_EXTENSIONS nothing changes: /x/ and /api/x/ are the SPA's
// client routes they always were, the config carries no extensions key and a
// cross-site POST to a page is not judged.
func TestAServerWithoutExtensionsBehavesAsBefore(t *testing.T) {
	srv := newTestServer(t)
	spa := do(t, srv, http.MethodGet, "/some/client/route", "")
	for _, path := range []string{"/x/sales/", "/api/x/sales/things", "/mcp/x/sales"} {
		rec := do(t, srv, http.MethodGet, path, "")
		if rec.Code != spa.Code || rec.Body.String() != spa.Body.String() {
			t.Fatalf("%s: %d %q, want the SPA's answer to any client route", path, rec.Code, rec.Body.String())
		}
	}
	rec := do(t, srv, http.MethodGet, "/api/config", "")
	if strings.Contains(rec.Body.String(), "extensions") {
		t.Fatalf("config = %s, want no extensions key", rec.Body.String())
	}
	r := httptest.NewRequest(http.MethodPost, "/x/sales/form", nil)
	r.Header.Set("Origin", "http://evil.example")
	if rec := serve(srv, r); rec.Code == http.StatusForbidden {
		t.Fatal("a page POST was judged without extensions")
	}
}

func TestExtensionProxyForwardsThePathQueryMethodAndBody(t *testing.T) {
	x := newStubExtension(t, "sales")
	srv, cookie := newExtensionServer(t, extEnv{list: "sales=" + x.URL}, false)
	for _, tc := range []struct{ method, target, body string }{
		{http.MethodGet, "/x/sales/", ""},
		{http.MethodGet, "/x/sales/assets/app.js?v=3", ""},
		{http.MethodPost, "/api/x/sales/companies?segment=dream100", `{"name":"Acme"}`},
		{http.MethodDelete, "/api/x/sales/companies/7", ""},
	} {
		rec := visit(srv, cookie, tc.method, tc.target, tc.body)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", tc.method, tc.target, rec.Code, rec.Body.String())
		}
		if want := "extension sales " + tc.method + " " + tc.target; rec.Body.String() != want {
			t.Fatalf("answer %q, want %q", rec.Body.String(), want)
		}
		_, body := x.lastRequest(t)
		if body != tc.body {
			t.Fatalf("%s %s: body %q, want %q", tc.method, tc.target, body, tc.body)
		}
	}
	// The bare name is the extension's entry with its slash.
	rec := visit(srv, cookie, http.MethodGet, "/x/sales?tab=today", "")
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/x/sales/?tab=today" {
		t.Fatalf("/x/sales: %d %q, want a redirect to /x/sales/", rec.Code, rec.Header().Get("Location"))
	}
}

func TestExtensionProxySignsTheVisitor(t *testing.T) {
	x := newStubExtension(t, "sales")
	srv, cookie := newExtensionServer(t, extEnv{list: "sales=" + x.URL}, false)
	before := time.Now()
	visit(srv, cookie, http.MethodGet, "/api/x/sales/me", "")
	r, _ := x.lastRequest(t)
	id, err := extension.Verify([]byte(extSecret), r.Header.Get(extension.HeaderIdentity), "sales", before)
	if err != nil {
		t.Fatalf("identity %q does not verify: %v", r.Header.Get(extension.HeaderIdentity), err)
	}
	if id.Login != "octocat" || id.Name != "The Octocat" {
		t.Fatalf("identity = %+v, want octocat, The Octocat", id)
	}
	if exp := time.Unix(id.Exp, 0); exp.Before(before.Add(55*time.Second)) || exp.After(time.Now().Add(61*time.Second)) {
		t.Fatalf("exp = %v, want a minute ahead", exp)
	}
	if _, err := extension.Verify([]byte(extSecret), r.Header.Get(extension.HeaderIdentity), "billing", before); err == nil {
		t.Fatal("the identity is good at another extension too")
	}
	for h, want := range map[string]string{
		extension.HeaderForge:     "github",
		extension.HeaderForgeHost: "github.com",
		"X-Forwarded-Host":        "aeman.test",
		"X-Forwarded-Proto":       "https",
		"X-Forwarded-Prefix":      "/x/sales",
	} {
		if got := r.Header.Get(h); got != want {
			t.Errorf("%s = %q, want %q", h, got, want)
		}
	}
}

func TestExtensionProxyStripsSpoofedAemanHeaders(t *testing.T) {
	x := newStubExtension(t, "sales")
	srv, cookie := newExtensionServer(t, extEnv{list: "sales=" + x.URL}, false)
	forged := extension.Sign([]byte(extSecret), extension.NewIdentity("admin", "", "sales", time.Now()))
	r := httptest.NewRequest(http.MethodGet, "/api/x/sales/me", nil)
	r.Host = "aeman.test"
	r.AddCookie(cookie)
	r.Header.Set(extension.HeaderIdentity, forged)
	r.Header.Set(extension.HeaderForgeToken, "stolen")
	r.Header.Set("X-Aeman-Whatever", "x")
	r.Header.Set("X-Forwarded-Prefix", "/elsewhere")
	r.Header.Set("X-Forwarded-Host", "evil.example")
	serve(srv, r)
	got, _ := x.lastRequest(t)
	if ids := got.Header.Values(extension.HeaderIdentity); len(ids) != 1 || ids[0] == forged {
		t.Fatalf("identity headers = %v, want aeman's one only", ids)
	}
	if got.Header.Get(extension.HeaderForgeToken) != "" || got.Header.Get("X-Aeman-Whatever") != "" {
		t.Fatal("a caller's X-Aeman-* header reached the extension")
	}
	if got.Header.Get("X-Forwarded-Prefix") != "/x/sales" || got.Header.Get("X-Forwarded-Host") != "aeman.test" {
		t.Fatalf("forwarded headers = %v", got.Header)
	}
}

func TestExtensionProxyForwardsNoCookieNorAuthorization(t *testing.T) {
	x := newStubExtension(t, "sales")
	srv, cookie := newExtensionServer(t, extEnv{list: "sales=" + x.URL}, false)
	r := httptest.NewRequest(http.MethodGet, "/x/sales/", nil)
	r.Host = "aeman.test"
	r.AddCookie(cookie)
	r.AddCookie(&http.Cookie{Name: "sales_pref", Value: "dense"})
	r.Header.Set("Authorization", "Bearer sid-octocat")
	serve(srv, r)
	got, _ := x.lastRequest(t)
	if got.Header.Get("Cookie") != "" || got.Header.Get("Authorization") != "" {
		t.Fatalf("Cookie %q / Authorization %q reached the extension", got.Header.Get("Cookie"), got.Header.Get("Authorization"))
	}
	if got.Header.Get(extension.HeaderIdentity) == "" {
		t.Fatal("the visitor came through the cookie and the identity is missing")
	}
}

// An extension may keep cookies of its own, but not aeman's: a Set-Cookie
// naming aeman_session would sign the visitor in as somebody else.
func TestAnExtensionCannotSetAemansCookies(t *testing.T) {
	x := newStubExtension(t, "sales")
	x.cookie = sessionCookie + "=planted; Path=/"
	srv, cookie := newExtensionServer(t, extEnv{list: "sales=" + x.URL}, false)
	rec := visit(srv, cookie, http.MethodGet, "/x/sales/", "")
	set := rec.Header().Values("Set-Cookie")
	if len(set) != 1 || !strings.HasPrefix(set[0], "sales_pref=") {
		t.Fatalf("Set-Cookie = %v, want the extension's own cookie only", set)
	}
}

func TestExtensionProxyForwardsTheForgeTokenOnlyToListedExtensions(t *testing.T) {
	sales := newStubExtension(t, "sales")
	billing := newStubExtension(t, "billing")
	srv, cookie := newExtensionServer(t, extEnv{list: "sales=" + sales.URL + ",billing=" + billing.URL, tokens: "sales"}, false)
	visit(srv, cookie, http.MethodGet, "/api/x/sales/me", "")
	visit(srv, cookie, http.MethodGet, "/api/x/billing/me", "")
	s, _ := sales.lastRequest(t)
	b, _ := billing.lastRequest(t)
	if s.Header.Get(extension.HeaderForgeToken) != "gh-token-octocat" {
		t.Fatalf("sales got forge token %q, want the visitor's", s.Header.Get(extension.HeaderForgeToken))
	}
	if b.Header.Get(extension.HeaderForgeToken) != "" {
		t.Fatal("billing is not listed and got the forge token")
	}
}

// A visitor aeman cannot name reaches the extension without an identity and
// is the extension's to refuse — the login page may well be public.
func TestAnAnonymousVisitorReachesTheExtensionWithoutAnIdentity(t *testing.T) {
	x := newStubExtension(t, "sales")
	for _, local := range []bool{false, true} {
		srv, _ := newExtensionServer(t, extEnv{list: "sales=" + x.URL, tokens: "sales"}, local)
		rec := visit(srv, nil, http.MethodGet, "/x/sales/", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("local=%v: %d", local, rec.Code)
		}
		r, _ := x.lastRequest(t)
		if r.Header.Get(extension.HeaderIdentity) != "" || r.Header.Get(extension.HeaderForgeToken) != "" {
			t.Fatalf("local=%v: an anonymous visitor carried identity %q", local, r.Header.Get(extension.HeaderIdentity))
		}
	}
}

// A single-user server signs for the person its credential belongs to, the
// same person the board itself is shown as.
func TestALocalServerSignsForItsCredentialsOwner(t *testing.T) {
	x := newStubExtension(t, "sales")
	cfg, _ := ParseExtensions(ExtensionsEnv{List: "sales=" + x.URL, Secret: extSecret, Tokens: "sales"})
	srv, err := New(Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Extensions: cfg, CLI: localCLI{token: "cli-token", login: "solo"}})
	if err != nil {
		t.Fatal(err)
	}
	srv.people.learnUser(forge.User{Login: "solo", Name: "Solo"})
	visit(srv, nil, http.MethodGet, "/api/x/sales/me", "")
	r, _ := x.lastRequest(t)
	id, err := extension.Verify([]byte(extSecret), r.Header.Get(extension.HeaderIdentity), "sales", time.Now())
	if err != nil || id.Login != "solo" {
		t.Fatalf("identity = %+v (%v), want solo", id, err)
	}
	if r.Header.Get(extension.HeaderForgeToken) != "cli-token" {
		t.Fatalf("forge token = %q", r.Header.Get(extension.HeaderForgeToken))
	}
	if r.Header.Get("X-Forwarded-Proto") != "http" {
		t.Fatalf("proto = %q, want http without TLS or a base URL", r.Header.Get("X-Forwarded-Proto"))
	}
}

func TestAnUnreachableExtensionIsAProblemOnTheAPIAndAPageOnPages(t *testing.T) {
	x := newStubExtension(t, "sales")
	srv, cookie := newExtensionServer(t, extEnv{list: "sales=" + x.URL}, false)
	x.Close()

	rec := visit(srv, cookie, http.MethodGet, "/api/x/sales/companies", "")
	if rec.Code != http.StatusBadGateway || rec.Header().Get("Content-Type") != "application/problem+json" {
		t.Fatalf("api: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	conformsToSchema(t, "Problem", rec.Body.Bytes())
	var p Problem
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	if p.Code != "extensionUnavailable" {
		t.Fatalf("code = %q", p.Code)
	}

	rec = visit(srv, cookie, http.MethodGet, "/x/sales/", "")
	if rec.Code != http.StatusBadGateway || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("page: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	if !strings.Contains(rec.Body.String(), "Sales") && !strings.Contains(rec.Body.String(), "sales") {
		t.Fatalf("the page does not say what is unavailable: %s", rec.Body.String())
	}
}

func TestAnUnknownExtensionIsNotProxied(t *testing.T) {
	x := newStubExtension(t, "sales")
	srv, cookie := newExtensionServer(t, extEnv{list: "sales=" + x.URL}, false)
	rec := visit(srv, cookie, http.MethodGet, "/api/x/billing/things", "")
	var p Problem
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	if rec.Code != http.StatusNotFound || p.Code != "unknownRoute" {
		t.Fatalf("/api/x/billing: %d %s, want 404 unknownRoute", rec.Code, rec.Body.String())
	}
	// A page of no extension is the board's own client route, as before.
	spa := visit(srv, cookie, http.MethodGet, "/some/client/route", "")
	rec = visit(srv, cookie, http.MethodGet, "/x/billing/", "")
	if rec.Code != spa.Code || rec.Body.String() != spa.Body.String() {
		t.Fatalf("/x/billing/: %d %q, want the SPA", rec.Code, rec.Body.String())
	}
	// The access answer is aeman's question, not a route a visitor drives
	// past the header — but it is the extension's to answer, so it is proxied
	// like any other; only the unclean path never leaves aeman.
	rec = visit(srv, cookie, http.MethodGet, "/api/x/sales/../../v1/views", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unclean path: %d, want 404", rec.Code)
	}
}

func TestExtensionProxyKeepsAemansBodyCap(t *testing.T) {
	x := newStubExtension(t, "sales")
	srv, cookie := newExtensionServer(t, extEnv{list: "sales=" + x.URL}, false)
	big := strings.Repeat("a", maxBodyBytes+1)
	rec := visit(srv, cookie, http.MethodPost, "/api/x/sales/import", big)
	var p Problem
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	if rec.Code != http.StatusRequestEntityTooLarge || p.Code != "bodyTooLarge" {
		t.Fatalf("%d %s, want 413 bodyTooLarge", rec.Code, rec.Body.String())
	}
	x.mu.Lock()
	reached := x.last != nil
	x.mu.Unlock()
	if reached {
		t.Fatal("an oversized body reached the extension")
	}
}

// The origin check guards every state-changing request a cookie alone
// authenticates: the extension's API and, since aeman signs the visitor into
// them too, its pages.
func TestExtensionProxyKeepsTheCrossSiteGuard(t *testing.T) {
	x := newStubExtension(t, "sales")
	srv, cookie := newExtensionServer(t, extEnv{list: "sales=" + x.URL}, false)
	for _, path := range []string{"/api/x/sales/companies", "/x/sales/form"} {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
		r.Host = "aeman.test"
		r.AddCookie(cookie)
		r.Header.Set("Origin", "https://evil.example")
		if rec := serve(srv, r); rec.Code != http.StatusForbidden {
			t.Fatalf("%s cross-site: %d, want 403", path, rec.Code)
		}
		r = httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
		r.Host = "aeman.test"
		r.AddCookie(cookie)
		r.Header.Set("Origin", "https://aeman.test")
		if rec := serve(srv, r); rec.Code != http.StatusOK {
			t.Fatalf("%s same-origin: %d, want 200", path, rec.Code)
		}
	}
}

type extConfig struct {
	Extensions []struct {
		Name, Title, Href string
	} `json:"extensions"`
}

func readConfig(t *testing.T, srv *Server, cookie *http.Cookie) (extConfig, string) {
	t.Helper()
	rec := visit(srv, cookie, http.MethodGet, "/api/config", "")
	var c extConfig
	if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	return c, rec.Body.String()
}

// The header learns an extension from its descriptor: not before it first
// answers, not while it is down, and under the title it gives now.
func TestExtensionDiscoveryRefreshes(t *testing.T) {
	x := newStubExtension(t, "sales")
	x.allow("octocat")
	x.up.Store(false)
	srv, cookie := newExtensionServer(t, extEnv{list: "sales=" + x.URL}, false)
	ctx := context.Background()

	srv.ext.refresh(ctx)
	if c, raw := readConfig(t, srv, cookie); len(c.Extensions) != 0 {
		t.Fatalf("an extension that never answered is offered: %s", raw)
	}
	if x.accessCalls.Load() != 0 {
		t.Fatal("aeman asked about access to an extension it has not discovered")
	}

	x.up.Store(true)
	srv.ext.refresh(ctx)
	c, raw := readConfig(t, srv, cookie)
	if len(c.Extensions) != 1 || c.Extensions[0].Name != "sales" || c.Extensions[0].Title != "Sales" || c.Extensions[0].Href != "/x/sales/" {
		t.Fatalf("config = %s, want the sales link", raw)
	}

	x.title.Store("Sales desk")
	srv.ext.refresh(ctx)
	if c, raw := readConfig(t, srv, cookie); len(c.Extensions) != 1 || c.Extensions[0].Title != "Sales desk" {
		t.Fatalf("config = %s, want the new title", raw)
	}

	x.up.Store(false)
	srv.ext.refresh(ctx)
	if c, raw := readConfig(t, srv, cookie); len(c.Extensions) != 0 {
		t.Fatalf("an extension that stopped answering is still offered: %s", raw)
	}
}

// A descriptor is believed only about the extension it was asked of: another
// name is a misconfiguration, and an entry outside /x/<name>/ would make the
// header link point anywhere.
func TestADescriptorIsBelievedOnlyAboutItself(t *testing.T) {
	var answer atomic.Value
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == extension.DescriptorPath {
			writeJSON(w, http.StatusOK, answer.Load())
			return
		}
		writeJSON(w, http.StatusOK, extension.Access{Read: true})
	}))
	defer stub.Close()
	srv, cookie := newExtensionServer(t, extEnv{list: "sales=" + stub.URL}, false)
	for _, tc := range []struct {
		desc      extension.Descriptor
		wantTitle string
		wantHref  string
	}{
		{extension.Descriptor{Name: "billing", Title: "Billing", Entry: "/x/billing/"}, "", ""},
		{extension.Descriptor{Name: "sales", Title: "", Entry: ""}, "sales", "/x/sales/"},
		{extension.Descriptor{Name: "sales", Title: "Sales", Entry: "https://evil.example/"}, "Sales", "/x/sales/"},
		{extension.Descriptor{Name: "sales", Title: "Sales", Entry: "/x/sales/today?seg=dream100"}, "Sales", "/x/sales/today?seg=dream100"},
	} {
		answer.Store(tc.desc)
		srv.ext.refresh(context.Background())
		srv.ext.forgetAccess()
		c, raw := readConfig(t, srv, cookie)
		if tc.wantHref == "" {
			if len(c.Extensions) != 0 {
				t.Fatalf("%+v: offered %s", tc.desc, raw)
			}
			continue
		}
		if len(c.Extensions) != 1 || c.Extensions[0].Title != tc.wantTitle || c.Extensions[0].Href != tc.wantHref {
			t.Fatalf("%+v: config %s, want %q at %q", tc.desc, raw, tc.wantTitle, tc.wantHref)
		}
	}
}

// The header offers an extension to whom it says may read it, asks once per
// visitor in two minutes, and asks nobody about an anonymous visitor.
func TestTheHeaderListsOnlyExtensionsTheVisitorMayRead(t *testing.T) {
	sales := newStubExtension(t, "sales")
	billing := newStubExtension(t, "billing")
	sales.allow("octocat")
	srv, cookie := newExtensionServer(t, extEnv{list: "sales=" + sales.URL + ",billing=" + billing.URL}, false)
	clock := time.Now()
	srv.ext.now = func() time.Time { return clock }
	srv.ext.refresh(context.Background())

	c, raw := readConfig(t, srv, cookie)
	if len(c.Extensions) != 1 || c.Extensions[0].Name != "sales" {
		t.Fatalf("config = %s, want sales only", raw)
	}
	readConfig(t, srv, cookie)
	if sales.accessCalls.Load() != 1 || billing.accessCalls.Load() != 1 {
		t.Fatalf("access asked %d/%d times, want once each within the cache", sales.accessCalls.Load(), billing.accessCalls.Load())
	}

	billing.allow("octocat")
	clock = clock.Add(extAccessTTL - time.Second)
	if c, _ := readConfig(t, srv, cookie); len(c.Extensions) != 1 {
		t.Fatal("the cached refusal was dropped early")
	}
	clock = clock.Add(2 * time.Second)
	c, raw = readConfig(t, srv, cookie)
	if len(c.Extensions) != 2 || c.Extensions[0].Name != "sales" || c.Extensions[1].Name != "billing" {
		t.Fatalf("config = %s, want both in the configured order once the cache expired", raw)
	}

	before := sales.accessCalls.Load()
	if c, raw := readConfig(t, srv, nil); len(c.Extensions) != 0 || strings.Contains(raw, `"extensions"`) {
		t.Fatalf("anonymous config = %s, want no extensions", raw)
	}
	if sales.accessCalls.Load() != before {
		t.Fatal("aeman asked about an anonymous visitor")
	}
}

// An access check that fails is a "no" for the header, remembered briefly:
// a dead extension must not slow every page load, nor stay hidden for long
// once it is back.
func TestAFailedAccessCheckHidesTheLinkBriefly(t *testing.T) {
	var fail atomic.Bool
	var calls atomic.Int32
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == extension.DescriptorPath {
			writeJSON(w, http.StatusOK, extension.Descriptor{Name: "sales", Title: "Sales", Entry: "/x/sales/"})
			return
		}
		calls.Add(1)
		if fail.Load() {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, extension.Access{Read: true})
	}))
	defer stub.Close()
	srv, cookie := newExtensionServer(t, extEnv{list: "sales=" + stub.URL}, false)
	clock := time.Now()
	srv.ext.now = func() time.Time { return clock }
	srv.ext.refresh(context.Background())

	fail.Store(true)
	if c, _ := readConfig(t, srv, cookie); len(c.Extensions) != 0 {
		t.Fatal("a failed check showed the link")
	}
	readConfig(t, srv, cookie)
	if calls.Load() != 1 {
		t.Fatalf("asked %d times, want the failure remembered", calls.Load())
	}
	fail.Store(false)
	clock = clock.Add(extAccessFailTTL + time.Second)
	if c, _ := readConfig(t, srv, cookie); len(c.Extensions) != 1 {
		t.Fatal("the link stayed hidden after the failure expired")
	}
}

func TestExtensionHostRedirects(t *testing.T) {
	x := newStubExtension(t, "sales")
	srv, _ := newExtensionServer(t, extEnv{list: "sales=" + x.URL, hosts: "sales.aeman.example.com=sales", base: "https://aeman.example.com"}, false)
	for _, tc := range []struct{ host, method, target, want string }{
		{"sales.aeman.example.com", http.MethodGet, "/", "https://aeman.example.com/x/sales/"},
		{"SALES.aeman.example.com:443", http.MethodGet, "/companies/7?tab=people", "https://aeman.example.com/x/sales/companies/7?tab=people"},
		{"sales.aeman.example.com", http.MethodGet, "/x/sales/today", "https://aeman.example.com/x/sales/today"},
		{"sales.aeman.example.com", http.MethodPost, "/api/x/sales/things", "https://aeman.example.com/x/sales/api/x/sales/things"},
	} {
		r := httptest.NewRequest(tc.method, tc.target, nil)
		r.Host = tc.host
		rec := serve(srv, r)
		if rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") != tc.want {
			t.Fatalf("%s %s%s: %d %q, want 307 to %q", tc.method, tc.host, tc.target, rec.Code, rec.Header().Get("Location"), tc.want)
		}
	}
	// Health probes and aeman's own host are untouched.
	for _, tc := range []struct{ host, target string }{
		{"sales.aeman.example.com", "/api/healthz"},
		{"aeman.example.com", "/"},
	} {
		r := httptest.NewRequest(http.MethodGet, tc.target, nil)
		r.Host = tc.host
		if rec := serve(srv, r); rec.Code == http.StatusTemporaryRedirect {
			t.Fatalf("%s%s: redirected, want it served", tc.host, tc.target)
		}
	}
}

// The OAuth base URL is the redirect's base when no other is given.
func TestExtensionHostRedirectDefaultsToTheSignInBase(t *testing.T) {
	x := newStubExtension(t, "sales")
	cfg, err := ParseExtensions(ExtensionsEnv{List: "sales=" + x.URL, Secret: extSecret, Hosts: "sales.aeman.test=sales", BaseURL: testBaseURL})
	if err != nil {
		t.Fatal(err)
	}
	cfg.BaseURL = ""
	srv, err := New(Options{
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:       &OAuthConfig{ClientID: "c", ClientSecret: "s", BaseURL: testBaseURL},
		Extensions: cfg,
	})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Host = "sales.aeman.test"
	if rec := serve(srv, r); rec.Header().Get("Location") != testBaseURL+"/x/sales/" {
		t.Fatalf("Location = %q", rec.Header().Get("Location"))
	}
	if _, err := New(Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Extensions: cfg}); err == nil {
		t.Fatal("hosts with no base to redirect to were accepted")
	}
}

func TestExtensionMCPRequiresAemansBearer(t *testing.T) {
	x := newStubExtension(t, "sales")
	srv, cookie := newExtensionServer(t, extEnv{list: "sales=" + x.URL}, false)
	for _, auth := range []string{"", "Bearer nonsense"} {
		r := httptest.NewRequest(http.MethodPost, "/mcp/x/sales", strings.NewReader(`{}`))
		r.Host = "aeman.test"
		r.AddCookie(cookie) // a session cookie is not a bearer
		if auth != "" {
			r.Header.Set("Authorization", auth)
		}
		rec := serve(srv, r)
		if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Header().Get("WWW-Authenticate"), testBaseURL+"/.well-known/oauth-protected-resource") {
			t.Fatalf("auth %q: %d %q, want 401 with the resource metadata", auth, rec.Code, rec.Header().Get("WWW-Authenticate"))
		}
	}
	x.mu.Lock()
	reached := x.last != nil
	x.mu.Unlock()
	if reached {
		t.Fatal("an unauthenticated MCP call reached the extension")
	}
}

func TestExtensionMCPForwardsTheIdentityToTheExtensionsMCP(t *testing.T) {
	x := newStubExtension(t, "sales")
	srv, _ := newExtensionServer(t, extEnv{list: "sales=" + x.URL, tokens: "sales"}, false)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	r := httptest.NewRequest(http.MethodPost, "/mcp/x/sales", strings.NewReader(body))
	r.Host = "aeman.test"
	r.Header.Set("Authorization", "Bearer sid-octocat")
	r.Header.Set("Mcp-Session-Id", "abc")
	rec := serve(srv, r)
	if rec.Code != http.StatusOK || rec.Body.String() != "extension sales POST /mcp" {
		t.Fatalf("%d %q, want the extension's /mcp", rec.Code, rec.Body.String())
	}
	got, sent := x.lastRequest(t)
	if sent != body {
		t.Fatalf("body = %q", sent)
	}
	if got.Header.Get("Authorization") != "" {
		t.Fatal("aeman's bearer reached the extension")
	}
	if got.Header.Get("Mcp-Session-Id") != "abc" {
		t.Fatal("the MCP protocol's own headers must pass")
	}
	id, err := extension.Verify([]byte(extSecret), got.Header.Get(extension.HeaderIdentity), "sales", time.Now())
	if err != nil || id.Login != "octocat" {
		t.Fatalf("identity = %+v (%v)", id, err)
	}
	if got.Header.Get(extension.HeaderForgeToken) != "gh-token-octocat" {
		t.Fatal("a listed extension's MCP did not get the forge token")
	}
	if got.Header.Get("X-Forwarded-Prefix") != "/mcp/x/sales" {
		t.Fatalf("prefix = %q", got.Header.Get("X-Forwarded-Prefix"))
	}

	r = httptest.NewRequest(http.MethodPost, "/mcp/x/billing", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer sid-octocat")
	if rec := serve(srv, r); rec.Code != http.StatusNotFound {
		t.Fatalf("/mcp/x/billing: %d, want 404", rec.Code)
	}
	// aeman's own MCP is still aeman's.
	r = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	if rec := serve(srv, r); rec.Code != http.StatusUnauthorized {
		t.Fatalf("/mcp without bearer: %d", rec.Code)
	}
}

// localCLI is a single-user server's credential: a token and its owner.
type localCLI struct{ token, login string }

func (c localCLI) Token(context.Context) (string, error) { return c.token, nil }
func (c localCLI) Login(context.Context) (string, error) { return c.login, nil }
