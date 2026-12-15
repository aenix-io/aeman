package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aenix-io/aeman/pkg/board"
	"github.com/aenix-io/aeman/pkg/boardservice"
)

// Link titles in git mode: a GitHub issue or PR referenced in a card's
// description resolves to its live title and state through the forge's REST
// API with the SERVER credential — the store keeps no per-visitor token. A
// PR's state is "merged" once merged; a reference the forge cannot show is
// left as it was; answers are cached; without a server credential nothing
// resolves and that is not an error the caller has to handle.

func fakeIssueForge(t *testing.T, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer srv-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/acme/app/issues/7":
			_, _ = w.Write([]byte(`{"title":"Login breaks on Safari","state":"open"}`))
		case "/repos/acme/app/issues/8":
			_, _ = w.Write([]byte(`{"title":"Fix the Safari login","state":"closed","pull_request":{"merged_at":"2026-08-20T10:00:00Z"}}`))
		case "/repos/acme/app/issues/9":
			_, _ = w.Write([]byte(`{"title":"Abandoned","state":"closed","pull_request":{"merged_at":null}}`))
		case "/repos/acme/app/issues/10":
			_, _ = w.Write([]byte(`{"title":"WIP: Safari login","state":"open","draft":true,"pull_request":{"merged_at":null}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestForgeLinksResolveIssueAndPullState(t *testing.T) {
	var calls atomic.Int32
	forge := fakeIssueForge(t, &calls)
	fl := newForgeLinks(forge.URL, guardedClient(forge), "srv-token")
	issue, err := fl.ResolveIssueRef(context.Background(), board.Link{URL: "https://github.com/acme/app/issues/7", Kind: "issue", Owner: "acme", Repo: "app", Number: 7})
	if err != nil || issue.Title != "Login breaks on Safari" || issue.State != "open" {
		t.Fatalf("issue = %+v, %v", issue, err)
	}
	merged, err := fl.ResolveIssueRef(context.Background(), board.Link{URL: "https://github.com/acme/app/pull/8", Kind: "pull", Owner: "acme", Repo: "app", Number: 8})
	if err != nil || merged.Title != "Fix the Safari login" || merged.State != "merged" {
		t.Fatalf("merged pull = %+v, %v", merged, err)
	}
	closed, err := fl.ResolveIssueRef(context.Background(), board.Link{URL: "https://github.com/acme/app/pull/9", Kind: "pull", Owner: "acme", Repo: "app", Number: 9})
	if err != nil || closed.State != "closed" {
		t.Fatalf("closed pull = %+v, %v", closed, err)
	}
	// An open pull request still a draft reads as a draft, as github.com
	// draws it; the card shows it greyed.
	draft, err := fl.ResolveIssueRef(context.Background(), board.Link{URL: "https://github.com/acme/app/pull/10", Kind: "pull", Owner: "acme", Repo: "app", Number: 10})
	if err != nil || draft.State != "draft" {
		t.Fatalf("draft pull = %+v, %v", draft, err)
	}
	// The link keeps everything it came with.
	if issue.URL == "" || issue.Kind != "issue" || issue.Owner != "acme" || issue.Repo != "app" || issue.Number != 7 {
		t.Fatalf("resolved link lost its identity: %+v", issue)
	}
	// Cached: the same reference again asks the forge nothing.
	before := calls.Load()
	if _, err := fl.ResolveIssueRef(context.Background(), board.Link{URL: "https://github.com/acme/app/issues/7", Kind: "issue", Owner: "acme", Repo: "app", Number: 7}); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != before {
		t.Fatal("a resolved reference was asked again within the TTL")
	}
}

func TestForgeLinksUnknownReferenceIsUnresolved(t *testing.T) {
	var calls atomic.Int32
	forge := fakeIssueForge(t, &calls)
	fl := newForgeLinks(forge.URL, guardedClient(forge), "srv-token")
	link := board.Link{URL: "https://github.com/acme/app/issues/404", Kind: "issue", Owner: "acme", Repo: "app", Number: 404}
	if _, err := fl.ResolveIssueRef(context.Background(), link); err == nil {
		t.Fatal("a reference the forge cannot show must stay unresolved (an error the service swallows)")
	}
	plain := board.Link{URL: "https://example.com/doc", Kind: "link"}
	if got, err := fl.ResolveIssueRef(context.Background(), plain); err != nil || got != plain {
		t.Fatalf("a plain link must pass through unchanged: %+v, %v", got, err)
	}
}

func TestForgeLinksWithoutServerCredentialResolveNothing(t *testing.T) {
	var calls atomic.Int32
	forge := fakeIssueForge(t, &calls)
	fl := newForgeLinks(forge.URL, guardedClient(forge), "")
	if _, err := fl.ResolveIssueRef(context.Background(), board.Link{URL: "https://github.com/acme/app/issues/7", Kind: "issue", Owner: "acme", Repo: "app", Number: 7}); err == nil {
		t.Fatal("without a credential nothing can be vouched for")
	}
	if calls.Load() != 0 {
		t.Fatal("no credential, no request")
	}
}

func TestForgeLinksCacheExpires(t *testing.T) {
	var calls atomic.Int32
	forge := fakeIssueForge(t, &calls)
	fl := newForgeLinks(forge.URL, guardedClient(forge), "srv-token")
	now := time.Date(2026, 8, 28, 12, 0, 0, 0, time.UTC)
	fl.now = func() time.Time { return now }
	link := board.Link{URL: "https://github.com/acme/app/issues/7", Kind: "issue", Owner: "acme", Repo: "app", Number: 7}
	for range 2 {
		if _, err := fl.ResolveIssueRef(context.Background(), link); err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("%d calls within the TTL, want 1", calls.Load())
	}
	now = now.Add(linksTTL + time.Second)
	if _, err := fl.ResolveIssueRef(context.Background(), link); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("%d calls after the TTL, want 2", calls.Load())
	}
	if !strings.HasPrefix(forge.URL, "http") {
		t.Fatal("sanity")
	}
}

// The REST and MCP doors serve a visitor through visibleBackend, which
// wrapped the store and dropped its link resolver on the way: a card's
// links went out with no title and no state, so a merged pull request never
// showed as merged (reported 2026-12-15). The wrapper resolves through the
// store it wraps.
func TestAVisitorsBackendResolvesLinks(t *testing.T) {
	var calls atomic.Int32
	forge := fakeIssueForge(t, &calls)
	store := &storeBackend{git: &gitSync{links: newForgeLinks(forge.URL, guardedClient(forge), "srv-token")}}
	var v any = &visibleBackend{Backend: store}
	resolver, ok := v.(boardservice.LinkResolver)
	if !ok {
		t.Fatal("the visitor's backend resolves no links")
	}
	merged, err := resolver.ResolveIssueRef(context.Background(), board.Link{URL: "https://github.com/acme/app/pull/8", Kind: "pull", Owner: "acme", Repo: "app", Number: 8})
	if err != nil || merged.State != "merged" {
		t.Fatalf("merged pull through the visitor's backend = %+v, %v", merged, err)
	}
}

// linksAppFake mints a token for the repositories of the organisations it is
// installed on, and refuses the rest, as GitHub answers an App that is not
// installed there.
type linksAppFake struct{ installed map[string]bool }

func (a linksAppFake) Token(_ context.Context, repoURL string) (string, error) {
	for owner := range a.installed {
		if strings.HasPrefix(repoURL, "https://github.com/"+owner+"/") {
			return "links-token", nil
		}
	}
	return "", errors.New("not installed")
}

// A reference to a PRIVATE repository of an organisation is read with the
// read-only links App installed there (G99): the server's own credential —
// an App installed on the board's repository alone — cannot read it. Where
// the links App is not installed (an organisation whose repositories are
// public anyway), the server's own credential reads the reference as
// before. The links App is OPTIONAL: set up only when cards link to private
// issues and pull requests the server's credential cannot read.
func TestAReferenceIsReadWithTheLinksAppWhereItIsInstalled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/repos/priv/app/issues/1" && r.Header.Get("Authorization") == "Bearer links-token":
			_, _ = w.Write([]byte(`{"title":"Private fix","state":"closed","pull_request":{"merged_at":"2026-12-01T10:00:00Z"}}`))
		case r.URL.Path == "/repos/open/lib/issues/2" && r.Header.Get("Authorization") == "Bearer srv-token":
			_, _ = w.Write([]byte(`{"title":"Public fix","state":"open"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	fl := newForgeLinks(srv.URL, guardedClient(srv), "srv-token")
	fl.app = linksAppFake{installed: map[string]bool{"priv": true}}
	private, err := fl.ResolveIssueRef(context.Background(), board.Link{URL: "https://github.com/priv/app/pull/1", Kind: "pull", Owner: "priv", Repo: "app", Number: 1})
	if err != nil || private.State != "merged" || private.Title != "Private fix" {
		t.Fatalf("a private reference through the links App = %+v, %v", private, err)
	}
	public, err := fl.ResolveIssueRef(context.Background(), board.Link{URL: "https://github.com/open/lib/pull/2", Kind: "pull", Owner: "open", Repo: "lib", Number: 2})
	if err != nil || public.State != "open" || public.Title != "Public fix" {
		t.Fatalf("a reference where the links App is not installed = %+v, %v", public, err)
	}
}
