// Command aeman is a short-term planning system whose storage is a git
// repository. It serves an embedded single-page application over a native
// JSON API and an MCP server, committing every change to the board's
// repositories on GitHub or GitLab. A single-user run takes its identity
// and credential from the environment, the OS keychain (`aeman login`) or
// the forge's own tool; a self-hosted one signs each visitor in over
// OAuth. `aeman migrate` copies a GitHub Projects v2 board in, once.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // board timezone by name works even in scratch containers

	"github.com/go-git/go-git/v5/storage/memory"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aenix-io/aeman/internal/forge"
	"github.com/aenix-io/aeman/internal/migrate"
	"github.com/aenix-io/aeman/internal/migrate/ghsource"
	"github.com/aenix-io/aeman/internal/server"
	"github.com/aenix-io/aeman/internal/tokenstore"
	"github.com/aenix-io/aeman/pkg/board"
	"github.com/aenix-io/aeman/pkg/boardservice"
	"github.com/aenix-io/aeman/pkg/gitstore"
	"github.com/aenix-io/aeman/pkg/mcpserver"
)

// version is overridden at build time via -ldflags "-X main.version=...".
var version = "dev"

// boardEnv reads the board number's environment variable. AEMAN_PROJECT is
// the pre-rename name and is still honoured: a rename that silently stops a
// deployment from booting is not a rename anyone should have to read release
// notes to survive.
func boardEnv() string {
	if v := os.Getenv("AEMAN_BOARD"); v != "" {
		return v
	}
	return os.Getenv("AEMAN_PROJECT")
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "aeman:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	// The board's days live in ONE time zone for every user (AEMAN_TZ, IANA
	// name): without it a teammate east of the server crosses their local
	// midnight and starts seeing deferred "tomorrow" cards on today's board.
	if tz := os.Getenv("AEMAN_TZ"); tz != "" {
		if err := board.SetLocation(tz); err != nil {
			return fmt.Errorf("AEMAN_TZ: %w", err)
		}
	}
	if len(args) == 0 {
		usage()
		return nil
	}
	switch args[0] {
	case "serve":
		return runServe(args[1:])
	case "mcp":
		return runMCP(args[1:])
	case "service":
		return runService(args[1:])
	case "init":
		return runInit(args[1:])
	case "migrate":
		return runMigrate(args[1:])
	case "ordering-report":
		return runOrderingReport(args[1:])
	case "login":
		return runLogin(args[1:])
	case "logout":
		return runLogout(args[1:])
	case "version", "--version", "-v":
		fmt.Println("aeman", version)
		return nil
	case "help", "--help", "-h":
		usage()
		return nil
	default:
		return fmt.Errorf("unknown command %q (run 'aeman help')", args[0])
	}
}

func usage() {
	fmt.Print(`aeman - short-term planning for engineering teams

Usage:
  aeman serve [flags]   Start the server and open the UI
  aeman mcp [flags]     Start the MCP server on stdio, or --listen for a shared daemon
  aeman service VERB    Install, uninstall or inspect the MCP daemon (install|uninstall|status)
  aeman init --repo URL Bootstrap an empty repository as a board
  aeman migrate [flags] Copy a GitHub Projects v2 board into a repository
  aeman ordering-report --repo name=url ...
                        Print what the schema-4 ordering migration would change
                        (files re-keyed, Team cells reordered); writes nothing
  aeman login [flags]   Store the forge token in the OS keychain
  aeman logout [flags]  Remove the stored token for the forge
  aeman version         Print the version
  aeman help            Show this help

The board's storage is a git repository: pass --repo name=url (or
AEMAN_REPOS) to serve and mcp. Without it the GitHub Projects v2 board
named by --owner/--board is served.

One process owns a data directory at a time. 'aeman service install' runs
the MCP daemon in the background and every client connects to it over
loopback HTTP instead of starting one of its own.

Run 'aeman serve --help', 'aeman mcp --help' or 'aeman init --help' for flags.
`)
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8765", "address to listen on")
	open := fs.Bool("open", true, "open the UI in a browser on start")
	verbose := fs.Bool("verbose", false, "enable debug logging")
	gf := addGitFlags(fs, os.Getenv)
	salesRepo := fs.String("sales-repo", os.Getenv("AEMAN_SALES_REPO"),
		"the sales module's private repository (HTTPS clone URL); the module is off without it (env AEMAN_SALES_REPO)")
	salesHost := fs.String("sales-host", os.Getenv("AEMAN_SALES_HOST"),
		"a host name of this server redirected to /sales, e.g. sales.aeman.example.com (env AEMAN_SALES_HOST)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	gitCfg, err := gf.config()
	if err != nil {
		return err
	}
	if gitCfg == nil {
		return fmt.Errorf("aeman serve needs the board's repository: --repo name=url (or AEMAN_REPOS)")
	}
	salesCfg := salesConfig(*salesRepo, *salesHost, osEnv)
	logger := newLogger(*verbose)

	// One chain for the whole run: the source that supplies the push
	// credential is the source the identity is read from.
	cli := cliFor(gitCfg.Forge, openStore(logger), osEnv, logger)
	fillGitToken(context.Background(), gitCfg, cli)

	// Multi-user OAuth mode is enabled when one forge's client credentials
	// are set in the environment (kept out of flags so secrets stay out of
	// `ps`); the pair must belong to the forge the board lives on.
	var auth *server.OAuthConfig
	id, secret, err := oauthPair(gitCfg.Forge, osEnv)
	if err != nil {
		return err
	}
	if id != "" {
		baseURL := os.Getenv("AEMAN_BASE_URL")
		if baseURL == "" {
			return fmt.Errorf("AEMAN_BASE_URL is required when %s OAuth is configured", gitCfg.Forge.Label())
		}
		if missing := missingTokens(gitCfg); len(missing) > 0 && gitCfg.App == nil {
			return fmt.Errorf("no credential for %s: in the OAuth mode the server pushes every repository of the board and asks %s who may read it with its own token — set AEMAN_GIT_TOKEN, a token per repository, or a GitHub App (AEMAN_GITHUB_APP_ID + key)",
				strings.Join(missing, ", "), gitCfg.Forge.Label())
		}
		auth = &server.OAuthConfig{
			ClientID:     id,
			ClientSecret: secret,
			BaseURL:      baseURL,
			Scopes:       os.Getenv("AEMAN_SCOPES"),
			SessionFile:  os.Getenv("AEMAN_SESSION_FILE"),
			SessionKey:   os.Getenv("AEMAN_SESSION_KEY"),
		}
	}

	srv, err := server.New(server.Options{
		Addr:    *addr,
		Version: version,
		Logger:  logger,
		Auth:    auth,
		Git:     gitCfg,
		Forge:   gitCfg.Forge,
		CLI:     cli,
		Sales:   salesCfg,
	})
	if err != nil {
		return err
	}
	// The data directory is claimed for as long as this process runs; hand
	// it back on the way out so the next start is not refused.
	defer srv.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *open {
		go openBrowser(srv.URL())
	}

	return srv.Run(ctx)
}

var openMCPBackend = server.OpenGitBackend

func runMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	verbose := fs.Bool("verbose", false, "enable debug logging")
	listen := fs.String("listen", os.Getenv("AEMAN_MCP_LISTEN"),
		"serve every client on this loopback address instead of stdio, e.g. 127.0.0.1:8766 (env AEMAN_MCP_LISTEN)")
	// No environment fallback: putting an unauthenticated board on the
	// network is a thing to type, not a thing to inherit.
	listenInsecure := fs.Bool("listen-insecure", false, "let --listen bind a non-loopback address, exposing the board to whoever can reach it")
	gf := addGitFlags(fs, os.Getenv)
	if err := fs.Parse(args); err != nil {
		return err
	}
	// Judge the address before anything opens the board: the clone below
	// takes up to two minutes, and a refusal that arrives after it has
	// already been paid for arrives too late to read as a typo.
	if *listen != "" {
		if err := checkListenAddr(*listen, *listenInsecure); err != nil {
			return err
		}
	} else if *listenInsecure {
		return fmt.Errorf("--listen-insecure without --listen: this process would speak stdio and expose nothing; pass --listen host:port")
	}
	gitCfg, err := gf.config()
	if err != nil {
		return err
	}
	if gitCfg == nil {
		return fmt.Errorf("aeman mcp needs the board's repository: --repo name=url (or AEMAN_REPOS)")
	}

	logger := newLogger(*verbose)

	// This process owns its own clone, cache and push; the board is the
	// configured repository, whatever board name a tool passes. The local
	// person is whoever the token belongs to — the one in the keychain
	// (`aeman login`), else the one gh or glab is signed in with.
	cli := cliFor(gitCfg.Forge, openStore(logger), osEnv, logger)
	fillGitToken(context.Background(), gitCfg, cli)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var (
		swap       *mcpServerSwap
		httpErr    chan error
		cancelHTTP context.CancelFunc
		drain      = func(context.Context) error { return nil }
	)
	if *listen != "" {
		swap = newMCPServerSwap(mcpserver.New(mcpserver.Config{Board: gitCfg.Repos[0].Name, Lock: true, Version: version}),
			func() daemonHealth { return daemonHealth{Status: "starting"} })
		var httpCtx context.Context
		httpCtx, cancelHTTP = context.WithCancel(ctx)
		defer cancelHTTP()
		httpErr = make(chan error, 1)
		go func() {
			httpErr <- serveMCPHTTP(httpCtx, *listen, mcpHTTPHandler(func() *mcp.Server { return swap.current() }, func() daemonHealth { return swap.health()() }), drain, logger)
		}()
		select {
		case err := <-httpErr:
			return err
		default:
		}
	}

	logger.Info("backend initialization started")
	gb, err := openMCPBackend(gitCfg, logger)
	if err != nil {
		if cancelHTTP != nil {
			cancelHTTP()
			if serveErr := <-httpErr; serveErr != nil {
				return serveErr
			}
		}
		return err
	}
	logger.Info("backend initialization complete")
	defer gb.Close()
	drain = gb.Drain
	cfg := mcpserver.Config{
		Board:   gitCfg.Repos[0].Name,
		Lock:    true,
		Version: version,
		// Scope the default (unspecified-view) list to the local user's own Me
		// board; best-effort via the credential chain, else the list stays
		// sprint-scoped.
		ResolveLogin: cli.Login,
		Backend:      gb.Backend(),
	}
	srv := mcpserver.New(cfg)

	// Attribute activity events to whoever the elected source's token
	// belongs to, and refuse a mutation while that owner is unknown.
	// Cached per TOKEN rather than per process: a token replaced by
	// `aeman login` in another terminal is re-read within the window and
	// its owner asked again.
	srv.AddReceivingMiddleware(mcpCredentialActor(cli))
	// One commit per tool call, not one per card a fan-out tool touches.
	srv.AddReceivingMiddleware(gb.MCPActionMiddleware())

	if *listen != "" {
		swap.set(srv, backendHealth(gb, gitCfg.UnpushedWarn))
		return <-httpErr
	}

	logger.Info("aeman MCP server ready on stdio", "repos", len(gitCfg.Repos))
	err = mcpserver.Serve(ctx, srv)
	// The client may close the pipe right after a mutation: wait for the
	// queue and push before exiting, so nothing is left only on disk.
	dctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if derr := drain(dctx); derr != nil {
		logger.Warn("final push failed; unpushed commits stay in the clone", "err", derr)
	}
	return err
}

var errCredentialOwnerUnknown = errors.New("the credential's owner could not be determined")

// mcpCredentialActor attributes a local MCP call to the owner of the elected
// credential. A token whose owner the forge cannot answer for may still read,
// but cannot write: an empty actor is reserved for work the server did itself,
// and accepting the mutation would permanently record the user as the server.
func mcpCredentialActor(credential forge.Credential) func(mcp.MethodHandler) mcp.MethodHandler {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			token, login, err := credential.TokenAndLogin(ctx)
			if err == nil && login != "" {
				ctx = boardservice.WithActor(ctx, login)
			}
			if err == nil && token != "" && login == "" && method == "tools/call" && !readOnlyMCPTool(req) {
				return nil, fmt.Errorf("%w; refusing the MCP mutation so it is not attributed to the server", errCredentialOwnerUnknown)
			}
			return next(ctx, method, req)
		}
	}
}

// readOnlyMCPTool is fail-closed: a new or malformed tool call is considered
// mutating until it is deliberately added here. These handlers only load the
// board or its history and never enqueue a write.
func readOnlyMCPTool(req mcp.Request) bool {
	call, ok := req.(*mcp.CallToolRequest)
	if !ok || call.Params == nil {
		return false
	}
	switch call.Params.Name {
	case "get_board", "list_cards", "get_card", "list_sprints", "list_day_logs",
		"list_log", "list_links", "list_notes", "list_processes":
		return true
	case "carry_over":
		var in struct {
			DryRun bool `json:"dryRun"`
		}
		return json.Unmarshal(call.Params.Arguments, &in) == nil && in.DryRun
	default:
		return false
	}
}

// resolveGitHubToken is the credential for reading a Projects v2 board:
// GITHUB_TOKEN/GH_TOKEN, then the keychain, then gh — aeman's local run
// mode, with the account pinned to github.com whatever forge the
// destination repository lives on. The board being copied is on GitHub.
func resolveGitHubToken(ctx context.Context, gh forge.Forge, store tokenstore.Store, log *slog.Logger) (string, error) {
	return resolveForgeToken(ctx, gh, cliFor(gh, store, osEnv, log))
}

// runInit bootstraps an empty repository as a board: board.yaml and the
// no-team group in one commit, pushed. Safe to run twice; a repository that
// already holds a board is left alone.
func runInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	title := fs.String("title", "aeman board", "the board's title")
	gf := addGitFlags(fs, os.Getenv)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := gf.config()
	if err != nil {
		return err
	}
	if cfg == nil {
		return fmt.Errorf("init needs --repo URL (or AEMAN_REPOS)")
	}
	log := newLogger(false)
	fillGitToken(context.Background(), cfg, cliFor(cfg.Forge, openStore(log), osEnv, log))
	remote := gitstore.Remote{URL: cfg.Repos[0].URL}
	if cfg.Token != "" {
		remote.Auth = cfg.Forge.GitAuth(cfg.Token)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := gitstore.InitBoard(ctx, memory.NewStorage(), remote, gitstore.Options{Committer: cfg.Committer}, *title); err != nil {
		return err
	}
	fmt.Printf("board initialised in %s\n", remote.URL)
	return nil
}

// runMigrate copies a GitHub Projects v2 board into a repository: snapshot
// as truth, events as history, verified, idempotent. The Projects board is
// never written.
func runMigrate(args []string) error {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	owner := fs.String("owner", os.Getenv("AEMAN_OWNER"), "GitHub org/user that owns the Projects v2 board")
	boardDefault, _ := strconv.Atoi(boardEnv())
	number := fs.Int("board", boardDefault, "GitHub Project number of the board to copy")
	title := fs.String("title", "aeman board", "the migrated board's title")
	dryRun := fs.Bool("dry-run", false, "build and verify everything, push nothing")
	force := fs.Bool("force", false, "write over a repository that already holds commits")
	reportPath := fs.String("report", "", "write the report (and the id table) to this file")
	gf := addGitFlags(fs, os.Getenv)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := gf.config()
	if err != nil {
		return err
	}
	if cfg == nil || *owner == "" || *number <= 0 {
		return fmt.Errorf("migrate needs --owner, --board and --repo URL")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := newLogger(false)
	store := openStore(log)
	tok, err := resolveGitHubToken(ctx, forge.NewGitHub(), store, log)
	if err != nil {
		return err
	}
	fillGitToken(ctx, cfg, cliFor(cfg.Forge, store, osEnv, log))
	remote := gitstore.Remote{URL: cfg.Repos[0].URL}
	if cfg.Token != "" {
		remote.Auth = cfg.Forge.GitAuth(cfg.Token)
	}
	rep, err := migrate.Run(ctx, ghsource.New(tok), memory.NewStorage(), remote, migrate.Options{
		Owner: *owner, Board: *number, Title: *title, Committer: cfg.Committer, DryRun: *dryRun, Force: *force,
	})
	if err != nil {
		return err
	}
	fmt.Print(rep.String())
	if *reportPath != "" {
		var b strings.Builder
		b.WriteString(rep.String())
		b.WriteString("\nid table (old → new):\n")
		keys := make([]string, 0, len(rep.IDMap))
		for k := range rep.IDMap {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "%s %s\n", k, rep.IDMap[k])
		}
		if err := os.WriteFile(*reportPath, []byte(b.String()), 0o600); err != nil {
			return fmt.Errorf("write report: %w", err)
		}
	}
	return nil
}

// newLogger builds a stderr logger. The MCP server speaks JSON-RPC on stdout, so
// logs must never go there.
func newLogger(verbose bool) *slog.Logger {
	level := slog.LevelInfo
	if verbose {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}

// openBrowser tries to open url in the default browser. Failure is non-fatal.
func openBrowser(url string) {
	time.Sleep(300 * time.Millisecond)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}
