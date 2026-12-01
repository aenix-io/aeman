package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/aenix-io/aeman/internal/sales"
	"github.com/aenix-io/aeman/internal/sales/pipedrive"
	"github.com/aenix-io/aeman/pkg/board"
	"github.com/aenix-io/aeman/pkg/gitstore"
)

// SalesConfig switches the sales module on (docs/design/sales.md): its own
// private repository beside the board's, and Pipedrive.
type SalesConfig struct {
	// RepoURL is the sales repository's HTTPS clone URL.
	RepoURL string
	// Token is the server's credential for it; empty falls back to the
	// board's (GitConfig.Token, else the GitHub App).
	Token string
	// PipedriveToken and PipedriveDomain connect Pipedrive; empty leaves the
	// module without the hand-over and the pipeline tab.
	PipedriveToken  string
	PipedriveDomain string
	// PipedriveReadOnly reads Pipedrive for the dashboard and refuses the
	// hand-over: a demo or staging server on the real account.
	PipedriveReadOnly bool
	// Host, when set, is a second host name of this server whose every
	// request is redirected to /sales on the board's base URL.
	Host string
	// SyncInterval is the push/fetch cadence; zero is a minute.
	SyncInterval time.Duration
}

// salesModule is the running module.
type salesModule struct {
	cfg   *SalesConfig
	store *sales.Store
	svc   *sales.Service

	// stop ends the sync loop and waits for it; Close calls it.
	stop func()

	mu     sync.Mutex
	rights map[string]salesRights // by login and token hash
}

type salesRights struct {
	read, write bool
	at          time.Time
}

// salesRightsTTL is how long the forge's answer about the sales repository
// is trusted: a revoked seat stops working within it.
const salesRightsTTL = 2 * time.Minute

// openSales opens the sales repository under the data directory and starts
// its sync. It needs git mode: the clone lives beside the board's.
func (s *Server) openSales(cfg *SalesConfig) error {
	if s.opts.Git == nil {
		return errors.New("the sales module needs the board's git mode (--repo)")
	}
	gc := s.opts.Git
	remote := gitstore.Remote{URL: cfg.RepoURL}
	tok := cfg.Token
	if tok == "" {
		tok = gc.Token
	}
	switch {
	case tok != "":
		remote.Auth = s.forge.GitAuth(tok)
	case gc.App != nil:
		remote.Auth = gc.App.GitAuthFor(cfg.RepoURL)
	}
	opts := gitstore.Options{Committer: gc.Committer}
	if opts.Committer.Name == "" {
		opts.Committer = gitstore.Identity{Name: "aeman", Email: "aeman@localhost"}
	}
	if gc.AuthorEmail != "" {
		tpl := gc.AuthorEmail
		opts.AuthorEmail = func(login string) string { return strings.ReplaceAll(tpl, "{login}", login) }
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	store, err := sales.Open(ctx, filepath.Join(gc.DataDir, "sales"), remote, opts, s.log)
	if err != nil {
		return err
	}
	var pd sales.Pipedrive
	if cfg.PipedriveToken != "" {
		pd = pipedrive.New(cfg.PipedriveToken, cfg.PipedriveDomain)
	}
	svc := sales.NewService(store, pd)
	svc.Location = board.Location()
	svc.PipedriveReadOnly = cfg.PipedriveReadOnly
	runCtx, cancelRun := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		store.Run(runCtx, cfg.SyncInterval)
	}()
	var once sync.Once
	stop := func() { once.Do(func() { cancelRun(); <-done }) }
	s.sales.Store(&salesModule{cfg: cfg, store: store, svc: svc, stop: stop, rights: map[string]salesRights{}})
	return nil
}

// salesAccess asks the forge, as the visitor, what they may do with the
// sales repository. A single-user server opens it to its one user.
func (s *Server) salesAccess(ctx context.Context, token, login string) (sales.Visitor, error) {
	v := sales.Visitor{Login: login}
	if s.auth == nil {
		v.CanRead, v.CanWrite = true, true
		return v, nil
	}
	if token == "" {
		return v, errors.New("not signed in")
	}
	m := s.sales.Load()
	if m == nil {
		return v, errors.New("the sales module is not open")
	}
	sum := sha256.Sum256([]byte(token))
	key := login + "\x00" + hex.EncodeToString(sum[:8])
	m.mu.Lock()
	r, ok := m.rights[key]
	m.mu.Unlock()
	if !ok || time.Since(r.at) > salesRightsTTL {
		read, write, err := s.forge.Access(ctx, s.httpClient, token, m.cfg.RepoURL)
		if err != nil {
			return v, err
		}
		r = salesRights{read: read, write: write, at: time.Now()}
		m.mu.Lock()
		m.rights[key] = r
		m.mu.Unlock()
	}
	v.CanRead, v.CanWrite = r.read, r.read && r.write
	return v, nil
}

// salesVisitor is salesAccess for an HTTP request.
func (s *Server) salesVisitor(r *http.Request) (sales.Visitor, error) {
	tok, login, err := s.apiTokens(r)
	if err != nil {
		return sales.Visitor{}, err
	}
	return s.salesAccess(r.Context(), tok, login)
}

// salesWho is salesAccess for an MCP call: the token and login the
// transport placed on the context.
func (s *Server) salesWho(ctx context.Context) (sales.Visitor, error) {
	tok, _ := ctx.Value(mcpTokenCtxKey{}).(string)
	login, _ := ctx.Value(mcpLoginCtxKey{}).(string)
	if login == "" {
		return sales.Visitor{}, errors.New("no authenticated login for this MCP request")
	}
	return s.salesAccess(ctx, tok, login)
}

// salesEnabledFor reports whether the module is on and the request's visitor
// may read it — what /api/config tells the board's header.
func (s *Server) salesEnabledFor(r *http.Request) bool {
	if s.sales.Load() == nil {
		return false
	}
	v, err := s.salesVisitor(r)
	return err == nil && v.CanRead
}

// salesHostRedirect sends every request on the sales host name to /sales on
// the board's base URL, so the short name works while the sign-in and its
// cookie stay on one origin.
func (s *Server) salesHostRedirect(next http.Handler) http.Handler {
	if s.opts.Sales == nil || s.opts.Sales.Host == "" {
		return next
	}
	host := strings.ToLower(s.opts.Sales.Host)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := strings.ToLower(r.Host)
		if i := strings.LastIndex(h, ":"); i > 0 && !strings.Contains(h[i:], "]") {
			h = h[:i]
		}
		if h != host || r.URL.Path == "/api/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		base := ""
		if s.auth != nil {
			base = strings.TrimRight(s.auth.baseURL(), "/")
		}
		p := r.URL.Path
		if !strings.HasPrefix(p, "/sales") {
			p = "/sales" + strings.TrimRight(p, "/")
		}
		target := base + p
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		// Not an open redirect: the target is this server's own base URL
		// (or a path on this host) with a path that always starts /sales.
		http.Redirect(w, r, target, http.StatusFound) //nolint:gosec // see above
	})
}

// drainSales pushes the sales commits on the way out.
func (s *Server) drainSales(ctx context.Context) error {
	m := s.sales.Load()
	if m == nil {
		return nil
	}
	return m.store.Sync(ctx)
}

// registerSales mounts /api/sales when the module is configured. The
// routes are built on the first request after the module opened: a server
// that started on the app-installation page opens it only once the board
// comes up.
func (s *Server) registerSales(mux *http.ServeMux) {
	if s.opts.Sales == nil {
		// Off is a missing route, said as JSON: without this the SPA's
		// catch-all would answer an API caller with a page.
		mux.HandleFunc("/api/sales/", func(w http.ResponseWriter, _ *http.Request) {
			writeProblem(w, problem(http.StatusNotFound, "unknownRoute", "no such route: the sales module is not configured on this server"))
		})
		return
	}
	var once sync.Once
	var routes http.Handler
	mux.Handle("/api/sales/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m := s.sales.Load()
		if m == nil {
			// Only while the board waits for its app installation, and the
			// setup gate answers that first; said the same way here.
			writeProblem(w, problem(http.StatusServiceUnavailable, "setupRequired", "the sales module opens with the board"))
			return
		}
		once.Do(func() {
			inner := http.NewServeMux()
			sales.NewHandler(m.svc, s.salesVisitor).Register(inner)
			routes = inner
		})
		routes.ServeHTTP(w, r)
	}))
}
