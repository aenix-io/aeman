package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The sales module rides the board's server: its routes beside /api/v1, the
// header's switch in /api/config, and the short host name redirected to
// /sales.

func salesServer(t *testing.T, host string) *Server {
	t.Helper()
	board := gitRemote(t)
	seedGitRemote(t, board)
	salesRemote := gitRemoteN(t, "sales") // an empty remote: the module starts it
	srv, err := New(Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Git: &GitConfig{
			Repos:   []RepoSpec{{Name: "board", URL: board.URL}},
			DataDir: t.TempDir(),
		},
		Sales: &SalesConfig{RepoURL: salesRemote.URL, Host: host},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	releaseDataDir(t, srv)
	srv.apiTokens = func(*http.Request) (string, string, error) { return "", "tester", nil }
	srv.gitBE.git.pushDelay = 0
	return srv
}

func TestSalesRoutesServeBesideTheBoard(t *testing.T) {
	srv := salesServer(t, "")
	rec := httptest.NewRecorder()
	srv.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/sales/companies", strings.NewReader(`{"name":"Acme"}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	srv.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sales/state", nil))
	var st struct {
		Me        string `json:"me"`
		CanWrite  bool   `json:"can_write"`
		Companies []struct {
			Name      string `json:"name"`
			CreatedBy string `json:"created_by"`
		} `json:"companies"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || st.Me != "tester" || !st.CanWrite || len(st.Companies) != 1 || st.Companies[0].CreatedBy != "tester" {
		t.Fatalf("state: %d %s", rec.Code, rec.Body.String())
	}
	// The SPA's catch-all answers /sales like any other page of the board
	// (a test binary carries no built frontend, so it says so — but it is
	// the page handler answering, not a missing route).
	rec = httptest.NewRecorder()
	srv.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sales/companies", nil))
	if rec.Code == http.StatusNotFound || strings.Contains(rec.Header().Get("Content-Type"), "problem") {
		t.Fatalf("/sales page: %d %s", rec.Code, rec.Body.String())
	}
}

func TestTheSalesHostRedirectsToSales(t *testing.T) {
	srv := salesServer(t, "sales.example.com")
	for path, want := range map[string]string{
		"/":                 "/sales",
		"/companies?x=1":    "/sales/companies?x=1",
		"/sales/people/abc": "/sales/people/abc",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "Sales.Example.com:443"
		rec := httptest.NewRecorder()
		srv.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != want {
			t.Errorf("%s → %d %q, want %q", path, rec.Code, rec.Header().Get("Location"), want)
		}
	}
	rec := httptest.NewRecorder()
	srv.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sales/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("the board's own host is not redirected: %d", rec.Code)
	}
}

func TestSalesIsOffWithoutARepository(t *testing.T) {
	board := gitRemote(t)
	seedGitRemote(t, board)
	srv := gitModeServer(t, board)
	rec := httptest.NewRecorder()
	srv.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sales/state", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"unknownRoute"`) {
		t.Fatalf("no sales repository, no sales routes — and a JSON answer, not the page: %d %s", rec.Code, rec.Body.String())
	}
}
