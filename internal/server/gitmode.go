package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-git/go-billy/v5/osfs"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/storage"
	"github.com/go-git/go-git/v5/storage/filesystem"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aenix-io/aeman/internal/forge"
	"github.com/aenix-io/aeman/pkg/boardservice"
	"github.com/aenix-io/aeman/pkg/gitstore"
)

// Git mode: the board is a git repository. The server clones it under the
// data directory (shallow — the current state), serves it from the cache,
// commits every request, pushes in the background and deepens the history
// to the configured horizon. One repository is one board: the request carries no board address —
// the board is the one the server was started with.

// RepoSpec names one domain: a repository and its label.
type RepoSpec struct {
	Name string
	URL  string
	// Token is this repository's own credential — a board may span two
	// organisations, and one token narrow enough for either cannot reach
	// both. Empty falls back to GitConfig.Token.
	Token string
}

// token is the credential this repository is read and written with.
func (s RepoSpec) token(fallback string) string {
	if s.Token != "" {
		return s.Token
	}
	return fallback
}

// GitConfig enables git mode.
type GitConfig struct {
	// Repos are the board's domains, primary first. Only the primary is
	// served for now.
	Repos []RepoSpec
	// Token is the push/fetch credential (HTTPS basic auth) for the
	// repositories that name none of their own; empty means an
	// unauthenticated transport (local file remotes, tests).
	Token string
	// App mints the server credential per repository from a GitHub App
	// installation instead of a static token: nothing to issue by hand,
	// nothing that quietly expires in a .env file. A repository that names
	// its own Token keeps it; the App covers the rest. GitHub only.
	App *forge.GitHubApp
	// LinksApp is an OPTIONAL read-only GitHub App (Issues and Pull requests
	// read, no Contents) installed on the organisations whose PRIVATE issues
	// and pull requests cards link to (G99). A reference to a repository it
	// is installed on is read with its installation token; every other one
	// with the server's own credential. Set it up only when such references
	// exist: the server's App is installed on the board's repository alone,
	// and widening its installation would widen its write too.
	LinksApp *forge.GitHubApp
	// Forge is the code host the repositories live on: it says how the
	// token travels over HTTPS (the basic-auth username differs per forge).
	// GitHub when nil.
	Forge forge.Forge
	// DataDir holds the clones (<DataDir>/repos/<name>).
	DataDir string
	// StateDir holds what must outlive the clones: the journal of commits
	// not pushed yet (journal.go). The clones are a cache; this is not.
	// Empty keeps no journal.
	StateDir string
	// StateDirIsDefault: nobody chose StateDir. One that cannot be made then
	// leaves the server without a journal, with a warning, as it ran before
	// there was one; a chosen one that cannot be made stops the start.
	StateDirIsDefault bool
	// History is the background deepening horizon; zero disables it.
	History time.Duration
	// HistoryMax caps on-demand deepening — a card's log cut by the horizon
	// fetches back to the card's creation, but never further than this.
	// Zero means no on-demand deepening.
	HistoryMax time.Duration
	// SyncInterval is the fetch cadence; zero disables the ticker.
	SyncInterval time.Duration
	// UnpushedWarn is the age of the oldest unpushed commit that turns
	// health red; zero means 5 minutes.
	UnpushedWarn time.Duration
	Committer    gitstore.Identity
	// AuthorEmail is the author email template ("{login}" substituted);
	// empty means <login>@aeman.
	AuthorEmail string
}

// openGit clones or reopens the primary repository and builds the store's
// backend over it. An unborn remote is refused with the command that fixes
// it: a server that invents a board on a typo in --repo is worse than one
// that stops.
func (s *Server) openGit(cfg *GitConfig) error {
	be, err := openGitStore(s.store, cfg, s.log, s.dataLock)
	if err != nil {
		return err
	}
	s.gitBE = be
	s.gitCfg = cfg
	if cfg.History > 0 {
		for _, d := range be.git.domains {
			go s.deepenInBackground(d.Repo, d.remote, cfg.History)
		}
	}
	return nil
}

// GitBackend is a git-mode store without an HTTP server — what `aeman mcp
// --repo` runs on: its own clone, cache, queue and push.
type GitBackend struct {
	be    *storeBackend
	board string // the board's name: its primary repository
	lock  *dataLock
}

// OpenGitBackend clones or reopens the configured repository and returns a
// backend over it. log may be nil.
func OpenGitBackend(cfg *GitConfig, log *slog.Logger) (*GitBackend, error) {
	if log == nil {
		log = slog.Default()
	}
	if len(cfg.Repos) == 0 {
		return nil, errors.New("git mode needs at least one --repo")
	}
	log.Info("backend data lock waiting")
	lock, err := lockDataDirWaiting(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	log.Info("backend data lock acquired")
	store := newBoardStore()
	store.log = log
	be, err := openGitStore(store, cfg, log, lock)
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	return &GitBackend{be: be, board: cfg.Repos[0].Name, lock: lock}, nil
}

// Backend is the boardservice.Backend to build a service on.
func (g *GitBackend) Backend() boardservice.Backend { return g.be }

// MCPActionMiddleware groups the writes of one MCP tool call into a single
// commit, so a fan-out tool over the loopback daemon does not write one commit
// per touched card (finding: MCP commit flooding). The HTTP MCP transport wires
// the same middleware itself.
func (g *GitBackend) MCPActionMiddleware() func(mcp.MethodHandler) mcp.MethodHandler {
	return stampMCPAction(g.be)
}

// Drain waits for the write queue and pushes — what a stdio MCP process
// does before it exits, so a client that closes the pipe right after a
// mutation loses nothing.
// It reports a queue that did not empty as an ERROR rather than pushing on
// in silence: what is left never became a commit and does not survive this
// process, so a caller that logs the error is the only thing standing
// between a lost change and nobody knowing.
func (g *GitBackend) Drain(ctx context.Context) error {
	if left := g.be.store.waitDrained(ctx); left > 0 {
		return fmt.Errorf("%w: %d change(s) never became commits and are lost with this process",
			errQueueNotDrained, left)
	}
	return g.be.syncNowWaiting(ctx, storeKey(g.board))
}

// errQueueNotDrained is a drain that ran out of time with writes still in the
// queue. It is not a push failure — unpushed COMMITS sit in the clone and the
// next start sends them — but a loss: these changes never became commits at
// all, and nothing outlives the process holding them.
var errQueueNotDrained = errors.New("the write queue did not drain")

// UnpushedAge is how long the oldest commit this process has failed to push
// has been waiting; zero when everything has landed. A stdio process lived
// one editor session and reported a failed push on the client's stderr; a
// daemon runs unattended for weeks, so this is what tells one that is
// working apart from one whose credential died a week ago.
func (g *GitBackend) UnpushedAge() time.Duration { return g.be.unpushedAge(storeKey(g.board)) }

// StoreLost reports the data directory removed under this process — see
// G90/G91 in docs/design/behavior-matrix.md — and never waits on a restore.
// ErrStoreRestoring is a loss the process is repairing by itself;
// ErrStoreTaken, which only a restart cures, a directory another process
// took. Neither names a path.
func (g *GitBackend) StoreLost() error { return g.be.git.storeLostPublic() }

// Close stops the background sync and maintenance and releases this
// process's claim on the data directory, so the next `aeman serve` or
// `aeman mcp` may open the clones. It does not drain the queue (Drain does),
// so it belongs on a process's way out rather than mid-life.
func (g *GitBackend) Close() error {
	g.be.git.stop()
	return g.lock.Close()
}

// openGitStore is the shared core: clone or reopen every domain under the
// data dir, check each has a board, build the store backend with its sync.
// Every configured repository must be initialised — a server that invents
// a domain on a typo in --repo is worse than one that stops.
func openGitStore(store *boardStore, cfg *GitConfig, log *slog.Logger, lock *dataLock) (*storeBackend, error) {
	f := cfg.Forge
	if f == nil {
		f = forge.NewGitHub()
	}
	// Issue/PR titles are still resolved against GitHub only; another
	// forge's token has no business there, so the lookups go
	// unauthenticated. The primary's credential does the asking — the
	// links point anywhere, and a per-domain token is not more entitled.
	linksToken := ""
	if f.Kind() == forge.GitHub && len(cfg.Repos) > 0 {
		linksToken = cfg.Repos[0].token(cfg.Token)
	}
	if len(cfg.Repos) == 0 {
		return nil, errors.New("git mode needs at least one --repo")
	}
	opts := gitstore.Options{Committer: cfg.Committer}
	if opts.Committer.Name == "" {
		opts.Committer = gitstore.Identity{Name: "aeman", Email: "aeman@localhost"}
	}
	if cfg.AuthorEmail != "" {
		tpl := cfg.AuthorEmail
		opts.AuthorEmail = func(login string) string { return strings.ReplaceAll(tpl, "{login}", login) }
	}
	journals := ""
	if cfg.StateDir != "" {
		var err error
		if journals, err = prepareJournals(cfg.StateDir, cfg.DataDir, log); err != nil {
			if !cfg.StateDirIsDefault {
				return nil, err
			}
			log.Warn("the default state directory cannot be made; running without a journal, so a write not pushed yet lives only in the cache — set --state to keep one",
				"state", cfg.StateDir, "err", err)
		}
	}
	if cfg.StateDir == "" && cfg.StateDirIsDefault {
		log.Warn("no default state directory could be found (no home directory); running without a journal, so a write not pushed yet lives only in the cache — set --state to keep one")
	}
	domains := make([]gitDomain, 0, len(cfg.Repos))
	seen := map[string]bool{}
	for _, spec := range cfg.Repos {
		if spec.Name == "" || seen[spec.Name] {
			return nil, fmt.Errorf("--repo needs a distinct name per repository (%q given twice or empty)", spec.Name)
		}
		seen[spec.Name] = true
		dir := filepath.Join(cfg.DataDir, "repos", spec.Name)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("data dir: %w", err)
		}
		remote := gitstore.Remote{URL: spec.URL}
		if tok := spec.token(cfg.Token); tok != "" {
			remote.Auth = f.GitAuth(tok)
		} else if cfg.App != nil {
			// Mint once before the clone: a repository the app is not
			// installed on must fail as itself (AppNotInstalledError — the
			// one startup trouble a page with a button fixes), not as a
			// bare 401 from the git transport.
			mintCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			_, err := cfg.App.Token(mintCtx, spec.URL)
			cancel()
			if err != nil {
				return nil, fmt.Errorf("%s: %w", spec.Name, err)
			}
			// The installation token is asked for on every request, so one
			// renewed between two pushes is picked up without re-wiring.
			remote.Auth = cfg.App.GitAuthFor(spec.URL)
		}
		ropts := opts
		if journals != "" {
			ropts.Journal = filepath.Join(journals, spec.Name+".json")
		}
		repo, err := openDomain(dir, spec, remote, ropts, log)
		if err != nil {
			return nil, err
		}
		domains = append(domains, gitDomain{Domain: gitstore.Domain{Name: spec.Name, Repo: repo}, remote: remote,
			restore: &domainRestore{dir: dir, opts: ropts, url: spec.URL}})
	}
	if err := migrateOrdering(domains, log); err != nil {
		return nil, err
	}
	if len(domains) > 1 {
		// Two repositories that already declare the same team cannot be
		// served as one board — the merge would fold two
		// different things into one. Refuse, naming both files.
		plain := make([]gitstore.Domain, 0, len(domains))
		for _, d := range domains {
			plain = append(plain, d.Domain)
		}
		snap, err := gitstore.LoadAll(plain)
		if err != nil {
			return nil, fmt.Errorf("read the board: %w", err)
		}
		if err := rosterCollision(snap); err != nil {
			return nil, err
		}
	}
	links := newForgeLinks(githubAPIBase, &http.Client{Timeout: 10 * time.Second}, linksToken)
	if cfg.LinksApp != nil && f.Kind() == forge.GitHub {
		links.app = cfg.LinksApp
	}
	if linksToken == "" && cfg.App != nil && f.Kind() == forge.GitHub && len(cfg.Repos) > 0 {
		app, primary := cfg.App, cfg.Repos[0].URL
		links.tokenFn = func(ctx context.Context) string {
			tok, err := app.Token(ctx, primary)
			if err != nil {
				log.Warn("app token for links", "err", err)
			}
			return tok
		}
	}
	return newGitBackend(store, domains, gitOptions{PushDelay: 300 * time.Millisecond, SyncInterval: cfg.SyncInterval,
		MaintainEvery: time.Hour, HistoryMax: cfg.HistoryMax, Logger: log, Lock: lock,
		// Issue/PR titles in card descriptions are read with the push
		// credential — the store has no per-visitor token any more.
		Links: links}), nil
}

// openDomain clones or reopens one repository and brings it up to date
// before anything is served: the refresh of a reopened clone, its journal,
// its schema, and a read that proves it is a board.
func openDomain(dir string, spec RepoSpec, remote gitstore.Remote, opts gitstore.Options, log *slog.Logger) (*gitstore.Repo, error) {
	repo, reopened, err := cloneOrOpen(dir, remote, opts, spec.URL, log)
	if err != nil {
		return nil, err
	}
	// Before the refresh: a rebase gives the clone's unpushed commits new
	// hashes, and the journal finds them by the old ones.
	if err := replayJournal(repo, remote, spec.Name, log); err != nil {
		return nil, err
	}
	if reopened {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		tip, _, fetchErr := repo.Fetch(ctx, remote)
		cancel()
		if fetchErr != nil {
			if !recoverableRefreshError(fetchErr) {
				return nil, fmt.Errorf("refresh %s: %w", spec.URL, fetchErr)
			}
			log.Warn("startup refresh failed; serving the intact local snapshot",
				"repo", spec.Name, "err", fetchErr)
		} else if _, err := repo.Rebase(tip); err != nil {
			return nil, fmt.Errorf("adopt refreshed %s: %w", spec.URL, err)
		}
	}
	if !repo.Head().IsZero() {
		// G18: an older schema is brought up to date before anything is
		// served; a newer one is refused right here.
		migrated, err := gitstore.MigrateSchema(repo)
		if err != nil {
			return nil, fmt.Errorf("schema of %s: %w", spec.URL, err)
		}
		if migrated {
			log.Info("repository schema migrated", "repo", spec.Name, "schema", gitstore.SchemaVersion)
		}
	}
	if _, err := gitstore.Load(repo); err != nil {
		if errors.Is(err, gitstore.ErrEmptyRepository) {
			return nil, initHint(spec.URL)
		}
		return nil, fmt.Errorf("read %s: %w", spec.URL, err)
	}
	log.Info("backend repository loaded", "repo", spec.Name, "reopened", reopened)
	return repo, nil
}

// migrateOrdering brings the board to schema 4 — the ordering model, which
// needs every repository at once (gitstore.MigrateOrdering) — and then places
// every task a direct writer left without a valid key (Q11), before anything
// is served. Both are one commit per repository, and both write nothing on a
// board that needs nothing.
func migrateOrdering(domains []gitDomain, log *slog.Logger) error {
	plain := make([]gitstore.Domain, 0, len(domains))
	for _, d := range domains {
		plain = append(plain, d.Domain)
	}
	report, err := gitstore.MigrateOrdering(plain, false)
	if err != nil {
		return fmt.Errorf("schema 4: %w", err)
	}
	if report.Migrated {
		log.Info("board migrated to schema 4 (ordering)", "files", report.Total(), "teamCellsReordered", len(report.Cells))
		for _, c := range report.Cells {
			log.Info("team cell reordered by the migration", "team", c.Team, "person", c.Person, "zone", c.Zone)
		}
	}
	ctx, flush := gitstore.WithScope(context.Background(), gitstore.Action{Name: "place", ID: gitstore.NewID(time.Now()),
		Summary: "place the tasks with no key"})
	n, err := boardservice.New(gitstore.NewMultiBackend(plain, gitstore.BackendOptions{})).Normalize(ctx, "")
	if err != nil {
		return fmt.Errorf("normalise the order: %w", err)
	}
	if _, err := flush(); err != nil {
		return fmt.Errorf("normalise the order: %w", err)
	}
	if n > 0 {
		log.Info("tasks with no key placed", "count", n)
	}
	return nil
}

// rosterCollision is the start-up refusal for a name two domains declare:
// one line per collision, both files named, so the fix is a rename away.
func rosterCollision(s gitstore.Snapshot) error {
	if len(s.Aliases) == 0 {
		return nil
	}
	domainOf := map[string]string{}
	for _, t := range s.Teams {
		domainOf[t.ID] = t.Domain
	}
	var b strings.Builder
	b.WriteString("the repositories declare the same name twice; rename one of each pair and start again:")
	for _, a := range s.Aliases {
		fmt.Fprintf(&b, "\n  %s %q: %s/%s and %s/%s", a.Kind, a.Name, domainOf[a.Winner], gitstore.TeamPath(a.Winner), a.Domain, gitstore.TeamPath(a.ID))
	}
	return errors.New(b.String())
}

// errUnbornRemote is a repository with no commits at all: the server refuses
// to invent a board in it (initHint names the command that does).
var errUnbornRemote = errors.New("repository has no board yet")

func initHint(url string) error {
	return fmt.Errorf("%w: run `aeman init --repo %s` first (%s)", errUnbornRemote, url, url)
}

// cloneRepo is gitstore.Clone; a test swaps it to see which depth ran.
var cloneRepo = gitstore.Clone

// cloneOrOpen reopens an existing clone (its unpushed commits included) or
// makes a shallow one; a shallow clone that fails is retried in full. A
// damaged clone is set aside — it may hold the only copy of a commit —
// unless the journal covers its branch (gitstore.JournalCovers), and then it
// is removed.
func cloneOrOpen(dir string, remote gitstore.Remote, opts gitstore.Options, url string, log *slog.Logger) (*gitstore.Repo, bool, error) {
	var storer *filesystem.Storage
	damaged := func(why string) error {
		if gitstore.JournalCovers(storer, opts) {
			return discardClone(dir, why, url, log)
		}
		return setAside(dir, why, url, log)
	}
	opts.Dir = dir // where Maintain runs `git repack`
	reportSetAside(dir, url, log)
	// A tmp_pack_* is a pack whose write never finished; nothing reads it.
	// Not filepath.Glob: dir comes from --data and may hold its metacharacters.
	packs := filepath.Join(dir, "objects", "pack")
	entries, err := os.ReadDir(packs)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Warn("could not look for partial packs", "repo", url, "path", packs, "err", err)
	}
	dropped := 0
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "tmp_pack_") {
			continue
		}
		f := filepath.Join(packs, e.Name())
		if err := os.Remove(f); err != nil {
			log.Warn("could not drop a partial pack", "repo", url, "path", f, "err", err)
			continue
		}
		dropped++
	}
	if dropped > 0 {
		log.Warn("dropped partial packs", "repo", url, "count", dropped)
	}
	storer = filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault())
	existing := gitstore.Open(storer, opts)
	switch err := existing.CheckStore(); {
	case err == nil:
		if !existing.Head().IsZero() {
			return existing, true, nil
		}
		// HEAD without the branch is what a failed clone leaves, and go-git
		// refuses to clone into it. Another local branch (the branch
		// setting changed) may hold commits never pushed, and so may any
		// object: with no branch left, telling a pushed commit from an
		// unpushed one would need the forge. Either is set aside; only an
		// unborn store, with no object at all, is emptied.
		why := ""
		branches, readErr := hasLocalBranch(storer)
		switch {
		case readErr != nil:
			why = "has no " + existing.Branch().Short() + " branch and a ref could not be read (" + readErr.Error() + ")"
		case branches:
			why = "has no " + existing.Branch().Short() + " branch but holds another"
		case holdsAFile(filepath.Join(dir, "objects")):
			why = "has no " + existing.Branch().Short() + " branch but holds objects"
		}
		if why != "" {
			if err := damaged(why); err != nil {
				return nil, false, err
			}
		} else if err := emptyDir(dir); err != nil {
			return nil, false, fmt.Errorf("reset clone dir: %w", err)
		}
		storer = filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault())
	case !errors.Is(err, gitstore.ErrStoreLost):
		return nil, false, err
	default:
		if !holdsAFile(dir) {
			break
		}
		if err := damaged("has no HEAD"); err != nil {
			return nil, false, err
		}
		storer = filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	r, err := cloneRepo(ctx, storer, remote, opts, 1)
	if err != nil && !errors.Is(err, gitstore.ErrEmptyRepository) && !errors.Is(err, transport.ErrEmptyRemoteRepository) {
		// The shallow attempt fails when the server does not speak shallow
		// or the transfer breaks off; either way it may leave an unborn
		// store behind. Empty it and clone in full: a failure that has
		// nothing to do with depth fails again here.
		if gitstore.Open(storer, opts).Head().IsZero() {
			if err := emptyDir(dir); err != nil {
				return nil, false, fmt.Errorf("reset clone dir: %w", err)
			}
			if err := os.MkdirAll(dir, 0o750); err != nil {
				return nil, false, fmt.Errorf("data dir: %w", err)
			}
		}
		storer = filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault())
		r, err = cloneRepo(ctx, storer, remote, opts, 0)
	}
	if err != nil {
		if errors.Is(err, gitstore.ErrEmptyRepository) || errors.Is(err, transport.ErrEmptyRemoteRepository) {
			return nil, false, initHint(url)
		}
		return nil, false, fmt.Errorf("clone %s: %w", url, err)
	}
	return r, false, nil
}

// setAside renames a damaged clone directory to <dir>.lost-<unix time> and
// recreates dir empty. Set aside rather than deleted: it may hold a write
// never pushed. A symlink is refused: renaming it would keep the target.
func setAside(dir, why, url string, log *slog.Logger) error {
	if fi, err := os.Lstat(dir); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		target, _ := filepath.EvalSymlinks(dir)
		return fmt.Errorf("clone directory %s is a symlink to %s and %s; move %s aside by hand and start again",
			dir, target, why, target)
	}
	aside := fmt.Sprintf("%s.lost-%d", dir, time.Now().Unix())
	if err := os.Rename(dir, aside); err != nil {
		return fmt.Errorf("set aside damaged clone %s; move it aside by hand and start again: %w", dir, err)
	}
	log.Warn("clone "+why+"; set aside and cloning afresh, it may hold unpushed commits",
		"repo", url, "aside", aside)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("data dir: %w", err)
	}
	return nil
}

// reportSetAside warns about every <dir>.lost-* next to dir, on every start:
// the start that set one aside said so once, and logs rotate while the
// copies keep taking space.
func reportSetAside(dir, url string, log *slog.Logger) {
	parent, prefix := filepath.Dir(dir), filepath.Base(dir)+".lost-"
	entries, err := os.ReadDir(parent)
	if err != nil {
		log.Warn("could not look for set-aside clones", "repo", url, "path", parent, "err", err)
		return
	}
	for _, e := range entries {
		suffix, ok := strings.CutPrefix(e.Name(), prefix)
		if !ok {
			continue
		}
		attrs := []any{"repo", url, "path", filepath.Join(parent, e.Name())}
		if unix, err := strconv.ParseInt(suffix, 10, 64); err == nil {
			attrs = append(attrs, "age", time.Since(time.Unix(unix, 0)).Round(time.Minute))
		}
		log.Warn("a set-aside clone is still on disk and may hold unpushed commits; "+
			"recover them and remove it (docs/api.md, Recovering a set-aside clone)", attrs...)
	}
}

// hasLocalBranch reports whether the store holds any refs/heads/*, and
// the error when its refs cannot all be read.
func hasLocalBranch(s storage.Storer) (bool, error) {
	refs, err := s.IterReferences()
	if err != nil {
		return false, err
	}
	defer refs.Close()
	found := false
	err = refs.ForEach(func(r *plumbing.Reference) error {
		if r.Name().IsBranch() {
			found = true
			return storer.ErrStop
		}
		return nil
	})
	return found, err
}

// lostFound is what a freshly formatted ext* volume holds at its root,
// unreadable to anyone but root; it is not a clone's content.
const lostFound = "lost+found"

// emptyDir removes what dir holds but keeps dir, which may be a mount point
// or sit under a parent the process cannot write.
func emptyDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() == lostFound {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// holdsAFile reports whether anything but directories lies under dir. A
// missing dir holds nothing; one that cannot be read through may hold
// anything, and counts as holding a file.
func holdsAFile(dir string) bool {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	held := false
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == lostFound && filepath.Dir(p) == root {
			return fs.SkipDir
		}
		if !d.IsDir() {
			held = true
			return fs.SkipAll
		}
		return nil
	})
	return held || (err != nil && !errors.Is(err, fs.ErrNotExist))
}

// recoverableRefreshError is deliberately narrow. A timeout or network
// outage may serve a previously validated local clone with an explicit
// warning; authentication, repository, history and storage failures still
// refuse startup instead of being mislabeled as offline operation.
func recoverableRefreshError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}

// deepenInBackground brings the history to the horizon after start-up, so
// the cold start stays a depth-1 clone and the log fills in behind it.
func (s *Server) deepenInBackground(repo *gitstore.Repo, remote gitstore.Remote, horizon time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := repo.DeepenSince(ctx, remote, time.Now().Add(-horizon)); err != nil {
		s.log.Warn("history deepen failed", "err", err)
		return
	}
	s.log.Info("history deepened", "horizon", horizon)
}

// gitBoard is the name the single configured board is served as: its
// primary repository's name ("board" when no repository is configured — a
// test server with an injected service).
func (s *Server) gitBoard() string {
	if s.gitCfg != nil && len(s.gitCfg.Repos) > 0 {
		return s.gitCfg.Repos[0].Name
	}
	return "board"
}

// drainAndPush is the shutdown path in git mode: wait for the queue, then
// push whatever is unpushed — one push, not N mutations.
//
// A queue that did not empty is SAID OUT LOUD. What is left at this point
// never became a commit, so it is not waiting in the clone for the next start
// — it is in this process's memory and goes with it, though the person who
// made those changes was told they were saved. Nothing else reports it
// either: /healthz counts commits in the clone, so a write that never became
// one is invisible there. A line in the log at the moment it happens is the
// only trace such a loss can leave.
func (s *Server) drainAndPush(ctx context.Context) error {
	if left := s.store.waitDrained(ctx); left > 0 {
		s.log.Error("the write queue did not drain before shutdown; changes that never became commits are lost",
			"unsaved", left)
	}
	if s.gitBE == nil {
		return nil
	}
	boardID := s.gitBoard()
	return s.gitBE.syncNowWaiting(ctx, storeKey(boardID))
}

// actionName is what a request is, for the commit it becomes: the name
// after /actions/, or the kind of write the method and route imply. Reads
// have none.
func actionName(method, path string) string {
	if method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions {
		return ""
	}
	if i := strings.Index(path, "/actions/"); i >= 0 {
		return strings.Trim(path[i+len("/actions/"):], "/")
	}
	rest := strings.TrimPrefix(path, "/api/v1/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	// The BOARD a write was made from is a path segment, and it names the
	// caller's place rather than the thing being written: a create is a
	// create whichever board it was typed into, so the segment is stepped
	// over (/views/{view}/cards → cards).
	if len(parts) >= 3 && parts[0] == "views" {
		parts = parts[2:]
	}
	verb := map[string]string{http.MethodPost: "create", http.MethodPatch: "update", http.MethodDelete: "delete"}[method]
	if verb == "" {
		verb = "write"
	}
	switch {
	case len(parts) >= 3 && parts[0] == "cards" && parts[2] == "notes":
		return map[string]string{"create": "note", "update": "note-edit", "delete": "note-delete"}[verb]
	case parts[0] == "cards":
		return verb
	case verb == "create":
		return "add-" + strings.TrimSuffix(parts[0], "s")
	}
	return verb + "-" + strings.TrimSuffix(parts[0], "s")
}

// actionMiddleware stamps a mutating /api/v1 request with its action: a
// fresh id and the route's name. In git mode every write the request makes
// joins that one commit.
//
// It also HOLDS the queue's worker for the length of the request. The worker
// starts on the first write and takes every op behind it that shares the
// action — so when it outran the request it found the queue momentarily
// empty, closed the group and committed again for the rest: a carry-over of
// twelve cards became two commits instead of one, on a loaded machine and
// never on a quiet one. Every commit moves the tip and costs the next write a
// fresh read of the whole board, which is what one-request-one-commit is for.
//
// Held means "not started yet", never "paused mid-flight": a request enqueues
// and returns, and the worker is kicked the moment it does. Only requests
// hold — the sweep and the title pass stamp actions of their own and drain as
// they always did, which is what keeps a hold from waiting on a caller that
// is itself waiting for the queue.
func (s *Server) actionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1") {
			if name := actionName(r.Method, r.URL.Path); name != "" {
				if err := s.gitBE.refuseLost(); err != nil {
					writeProblem(w, problem(http.StatusServiceUnavailable, "storeLost", err.Error()))
					return
				}
				id := gitstore.NewID(time.Now())
				r = r.WithContext(withAction(r.Context(), id, name))
				if s.gitBE != nil {
					s.gitBE.holdAction(id)
					defer s.gitBE.releaseAction(id)
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// unpushedWarn is the health threshold.
func (s *Server) unpushedWarn() time.Duration {
	if s.gitCfg != nil && s.gitCfg.UnpushedWarn > 0 {
		return s.gitCfg.UnpushedWarn
	}
	return 5 * time.Minute
}
