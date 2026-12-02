package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"

	"github.com/aenix-io/aeman/pkg/extension"
)

// Extensions (docs/design/extensions.md, ADR 0005): separate services aeman
// shows as part of itself. aeman proxies /x/<name>/…, /api/x/<name>/… and
// /mcp/x/<name> to them, signs the visitor into every forwarded request, and
// draws a header link to each one the visitor may read. It knows nothing of
// what an extension does.

const (
	// minExtensionSecret is the shortest HMAC key accepted: SHA-256's block
	// of strength. `openssl rand -hex 32` makes one.
	minExtensionSecret = 32
	// discoveryInterval is how often every extension is asked what it is.
	discoveryInterval = 5 * time.Minute
	// extAccessTTL is how long a visitor's answer from an extension's access
	// check is kept; extAccessFailTTL how long a failed check hides the link.
	extAccessTTL     = 2 * time.Minute
	extAccessFailTTL = 30 * time.Second
	// extensionAskTimeout bounds aeman's own questions to an extension (the
	// descriptor, the access check): /api/config waits on the second.
	extensionAskTimeout = 3 * time.Second
	// maxAccessEntries bounds the access cache; expired answers are swept
	// once it is reached.
	maxAccessEntries = 4096
)

// ExtensionsEnv is the configuration as the environment spells it.
type ExtensionsEnv struct {
	// List is AEMAN_EXTENSIONS: comma-separated name=url.
	List string
	// Secret is AEMAN_EXTENSION_SECRET, the HMAC key every extension shares.
	Secret string
	// Hosts is AEMAN_EXTENSION_HOSTS: comma-separated host=name.
	Hosts string
	// Tokens is AEMAN_EXTENSION_TOKENS: names that get the forge token.
	Tokens string
	// BaseURL is AEMAN_BASE_URL, where a host redirect sends the visitor.
	BaseURL string
}

// Extension is one configured extension.
type Extension struct {
	Name string
	// URL is where the extension listens, without a trailing slash; the
	// proxied path is appended to it unchanged.
	URL *url.URL
	// ForgeToken is whether the visitor's forge token is forwarded.
	ForgeToken bool
}

// ExtensionsConfig is the parsed configuration Options.Extensions carries.
type ExtensionsConfig struct {
	Extensions []Extension
	Secret     []byte
	// Hosts maps a lowercased host (no port) to the extension it redirects to.
	Hosts map[string]string
	// BaseURL is aeman's public origin for the host redirect; the OAuth
	// base URL when empty.
	BaseURL string
}

// ParseExtensions reads the environment's extension settings. No list is no
// extensions at all — nil, and the server behaves as it always has; the
// other settings without a list are a half-written deployment and refused.
func ParseExtensions(e ExtensionsEnv) (*ExtensionsConfig, error) {
	list := splitCommaList(e.List)
	if len(list) == 0 {
		if len(splitCommaList(e.Hosts)) > 0 || len(splitCommaList(e.Tokens)) > 0 {
			return nil, errors.New("AEMAN_EXTENSION_HOSTS / AEMAN_EXTENSION_TOKENS name extensions, and AEMAN_EXTENSIONS lists none")
		}
		return nil, nil
	}
	cfg := &ExtensionsConfig{Hosts: map[string]string{}}
	seen := map[string]bool{}
	for _, item := range list {
		name, raw, ok := strings.Cut(item, "=")
		name, raw = strings.TrimSpace(name), strings.TrimSpace(raw)
		if !ok || raw == "" {
			return nil, fmt.Errorf("AEMAN_EXTENSIONS: %q is not name=url", item)
		}
		if !extension.ValidName(name) {
			return nil, fmt.Errorf("AEMAN_EXTENSIONS: %q is not a name ([a-z][a-z0-9-]*)", name)
		}
		if seen[name] {
			return nil, fmt.Errorf("AEMAN_EXTENSIONS: %q is listed twice", name)
		}
		seen[name] = true
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return nil, fmt.Errorf("AEMAN_EXTENSIONS: %s: %q is not an http(s) URL without a query", name, raw)
		}
		u.Path = strings.TrimRight(u.Path, "/")
		u.RawPath = ""
		cfg.Extensions = append(cfg.Extensions, Extension{Name: name, URL: u})
	}
	secret := strings.TrimSpace(e.Secret)
	if len(secret) < minExtensionSecret {
		return nil, fmt.Errorf("AEMAN_EXTENSION_SECRET must be at least %d characters (e.g. `openssl rand -hex 32`)", minExtensionSecret)
	}
	cfg.Secret = []byte(secret)
	for _, name := range splitCommaList(e.Tokens) {
		if !seen[name] {
			return nil, fmt.Errorf("AEMAN_EXTENSION_TOKENS: %q is not in AEMAN_EXTENSIONS", name)
		}
		for i := range cfg.Extensions {
			if cfg.Extensions[i].Name == name {
				cfg.Extensions[i].ForgeToken = true
			}
		}
	}
	if base := strings.TrimSpace(e.BaseURL); base != "" {
		u, err := url.Parse(base)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("AEMAN_BASE_URL: %q is not an http(s) URL", base)
		}
		cfg.BaseURL = strings.TrimRight(base, "/")
	}
	for _, item := range splitCommaList(e.Hosts) {
		host, name, ok := strings.Cut(item, "=")
		host, name = strings.ToLower(strings.TrimSpace(host)), strings.TrimSpace(name)
		if !ok || host == "" {
			return nil, fmt.Errorf("AEMAN_EXTENSION_HOSTS: %q is not host=name", item)
		}
		if !seen[name] {
			return nil, fmt.Errorf("AEMAN_EXTENSION_HOSTS: %q is not in AEMAN_EXTENSIONS", name)
		}
		cfg.Hosts[host] = name
	}
	if len(cfg.Hosts) > 0 && cfg.BaseURL == "" {
		return nil, errors.New("AEMAN_EXTENSION_HOSTS redirects to AEMAN_BASE_URL, which is not set")
	}
	return cfg, nil
}

func splitCommaList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// extensions is the running side of the configuration: what each extension
// said it is, and what it said about each visitor lately.
type extensions struct {
	log    *slog.Logger
	secret []byte
	hosts  map[string]string
	base   string
	list   []*extensionEntry
	byName map[string]*extensionEntry
	client *http.Client
	now    func() time.Time

	mu     sync.Mutex
	access map[string]accessAnswer
}

type extensionEntry struct {
	Extension
	mu sync.Mutex
	// desc is the extension's last descriptor; nil while it does not answer.
	desc *extension.Descriptor
}

type accessAnswer struct {
	read  bool
	until time.Time
}

// extensionLink is one entry of /api/config's extensions: what the header
// draws for an extension the visitor may read.
type extensionLink struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Href  string `json:"href"`
}

// newServerExtensions builds the running extensions for a server: the host
// redirect's base is the configured one, else the sign-in's.
func newServerExtensions(opts Options) (*extensions, error) {
	cfg := opts.Extensions
	base := cfg.BaseURL
	if base == "" && opts.Auth != nil {
		base = strings.TrimRight(opts.Auth.BaseURL, "/")
	}
	if len(cfg.Hosts) > 0 && base == "" {
		return nil, errors.New("AEMAN_EXTENSION_HOSTS redirects to AEMAN_BASE_URL, which is not set")
	}
	return newExtensions(cfg, base, opts.Logger), nil
}

func newExtensions(cfg *ExtensionsConfig, base string, log *slog.Logger) *extensions {
	x := &extensions{
		log:    log,
		secret: cfg.Secret,
		hosts:  cfg.Hosts,
		base:   base,
		byName: map[string]*extensionEntry{},
		client: &http.Client{Timeout: extensionAskTimeout},
		now:    time.Now,
		access: map[string]accessAnswer{},
	}
	for _, e := range cfg.Extensions {
		entry := &extensionEntry{Extension: e}
		x.list = append(x.list, entry)
		x.byName[e.Name] = entry
	}
	return x
}

// watch asks every extension what it is at once and every discoveryInterval
// after, until ctx ends.
func (x *extensions) watch(ctx context.Context) {
	x.refresh(ctx)
	t := time.NewTicker(discoveryInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			x.refresh(ctx)
		}
	}
}

// refresh asks every extension for its descriptor, all at once.
func (x *extensions) refresh(ctx context.Context) {
	var wg sync.WaitGroup
	for _, e := range x.list {
		wg.Add(1)
		go func() {
			defer wg.Done()
			desc, err := x.describe(ctx, e)
			e.mu.Lock()
			was := e.desc != nil
			e.desc = desc
			e.mu.Unlock()
			switch {
			case err != nil && was:
				x.log.Warn("extension stopped answering; hidden from the header", "extension", e.Name, "err", err)
			case err != nil:
				x.log.Debug("extension does not answer", "extension", e.Name, "err", err)
			case !was:
				x.log.Info("extension discovered", "extension", e.Name, "title", desc.Title)
			}
		}()
	}
	wg.Wait()
}

// describe reads one descriptor and makes it safe to draw: the name must be
// the one configured, the title defaults to the name, and the entry stays
// under the extension's own prefix — anything else would let a descriptor
// point aeman's header anywhere.
func (x *extensions) describe(ctx context.Context, e *extensionEntry) (*extension.Descriptor, error) {
	ctx, cancel := context.WithTimeout(ctx, extensionAskTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.URL.String()+extension.DescriptorPath, nil)
	if err != nil {
		return nil, err
	}
	var d extension.Descriptor
	if err := x.askJSON(req, &d); err != nil {
		return nil, err
	}
	if d.Name != e.Name {
		return nil, fmt.Errorf("the descriptor names %q", d.Name)
	}
	d.Title = strings.TrimSpace(d.Title)
	if d.Title == "" {
		d.Title = e.Name
	}
	if r := []rune(d.Title); len(r) > 64 {
		d.Title = string(r[:64])
	}
	if prefix := "/x/" + e.Name + "/"; !strings.HasPrefix(d.Entry, prefix) {
		d.Entry = prefix
	}
	return &d, nil
}

func (x *extensions) askJSON(req *http.Request, v any) error {
	resp, err := x.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %d", req.URL.Path, resp.StatusCode)
	}
	return json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 64<<10)).Decode(v)
}

// forgetAccess drops every cached access answer.
func (x *extensions) forgetAccess() {
	x.mu.Lock()
	x.access = map[string]accessAnswer{}
	x.mu.Unlock()
}

func (x *extensions) cachedAccess(key string) (bool, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	a, ok := x.access[key]
	if !ok || !x.now().Before(a.until) {
		return false, false
	}
	return a.read, true
}

func (x *extensions) rememberAccess(key string, read bool, ttl time.Duration) {
	x.mu.Lock()
	defer x.mu.Unlock()
	now := x.now()
	if len(x.access) >= maxAccessEntries {
		for k, a := range x.access {
			if !now.Before(a.until) {
				delete(x.access, k)
			}
		}
	}
	x.access[key] = accessAnswer{read: read, until: now.Add(ttl)}
}

// extVisitor is who a forwarded request is signed for.
type extVisitor struct {
	login string
	token string
}

// extensionVisitor names the browser visitor: the session's person in OAuth
// mode, the credential's owner on a single-user server. False is an
// anonymous visitor, forwarded without an identity.
func (s *Server) extensionVisitor(r *http.Request) (extVisitor, bool) {
	if s.auth != nil {
		sess, ok := s.auth.session(r)
		if !ok {
			return extVisitor{}, false
		}
		return extVisitor{login: sess.login, token: sess.token}, true
	}
	tok, login, err := s.apiTokens(r)
	if err != nil || login == "" {
		return extVisitor{}, false
	}
	return extVisitor{login: login, token: tok}, true
}

// stampIdentity writes aeman's headers for e onto h: the signed identity,
// the forge token where e is listed for it, and the forge's kind and host.
func (s *Server) stampIdentity(h http.Header, e *extensionEntry, v *extVisitor) {
	h.Set(extension.HeaderForge, string(s.forge.Kind()))
	h.Set(extension.HeaderForgeHost, s.forgeHost())
	if v == nil {
		return
	}
	name := s.people.person(v.login).Name
	h.Set(extension.HeaderIdentity, extension.Sign(s.ext.secret, extension.NewIdentity(v.login, name, e.Name, time.Now())))
	if e.ForgeToken && v.token != "" {
		h.Set(extension.HeaderForgeToken, v.token)
	}
}

// visibleExtensions is the header's list for a visitor: every discovered
// extension whose access check says read, in the configured order. The
// checks run side by side and are cached per visitor.
func (s *Server) visibleExtensions(ctx context.Context, v extVisitor) []extensionLink {
	type candidate struct {
		e    *extensionEntry
		desc extension.Descriptor
	}
	var cands []candidate
	for _, e := range s.ext.list {
		e.mu.Lock()
		d := e.desc
		e.mu.Unlock()
		if d != nil {
			cands = append(cands, candidate{e, *d})
		}
	}
	read := make([]bool, len(cands))
	var wg sync.WaitGroup
	for i, c := range cands {
		key := c.e.Name + "\x00" + v.login
		if ok, hit := s.ext.cachedAccess(key); hit {
			read[i] = ok
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := s.askAccess(ctx, c.e, v)
			if err != nil {
				s.log.Warn("extension access check failed; link hidden", "extension", c.e.Name, "login", v.login, "err", err)
				s.ext.rememberAccess(key, false, extAccessFailTTL)
				return
			}
			read[i] = ok
			s.ext.rememberAccess(key, ok, extAccessTTL)
		}()
	}
	wg.Wait()
	var out []extensionLink
	for i, c := range cands {
		if read[i] {
			out = append(out, extensionLink{Name: c.e.Name, Title: c.desc.Title, Href: c.desc.Entry})
		}
	}
	return out
}

// askAccess asks e whether v may read it.
func (s *Server) askAccess(ctx context.Context, e *extensionEntry, v extVisitor) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, extensionAskTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.URL.String()+"/api/x/"+e.Name+"/access", nil)
	if err != nil {
		return false, err
	}
	s.stampIdentity(req.Header, e, &v)
	var a extension.Access
	if err := s.ext.askJSON(req, &a); err != nil {
		return false, err
	}
	return a.Read, nil
}

// registerExtensions mounts the proxied paths. /mcp/x/ is mounted with the
// MCP transport, in OAuth mode only (registerExtensionMCP).
func (s *Server) registerExtensions(mux *http.ServeMux, spa http.Handler) {
	mux.HandleFunc("/api/x/", func(w http.ResponseWriter, r *http.Request) {
		name, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/x/"), "/")
		e := s.ext.byName[name]
		if e == nil {
			s.handleUnknownRoute(w, r)
			return
		}
		v, ok := s.extensionVisitor(r)
		s.proxyExtension(w, r, e, visitorOrNil(v, ok), "/x/"+e.Name, "", kindAPI)
	})
	mux.HandleFunc("/x/", func(w http.ResponseWriter, r *http.Request) {
		name, rest, slash := strings.Cut(strings.TrimPrefix(r.URL.Path, "/x/"), "/")
		e := s.ext.byName[name]
		if e == nil {
			// Not an extension: the board's own client route, as it was.
			spa.ServeHTTP(w, r)
			return
		}
		if !slash && rest == "" {
			target := "/x/" + e.Name + "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			// The target is this extension's own prefix on this origin.
			http.Redirect(w, r, target, http.StatusMovedPermanently) //nolint:gosec // same-origin path built from a configured name
			return
		}
		v, ok := s.extensionVisitor(r)
		s.proxyExtension(w, r, e, visitorOrNil(v, ok), "/x/"+e.Name, "", kindPage)
	})
}

// registerExtensionMCP mounts /mcp/x/<name> behind the bearer check /mcp
// itself uses: the same tokens, the same 401 with the resource metadata.
func (s *Server) registerExtensionMCP(mux *http.ServeMux) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/mcp/x/"), "/")
		e := s.ext.byName[name]
		if e == nil {
			s.handleUnknownRoute(w, r)
			return
		}
		info := auth.TokenInfoFromContext(r.Context())
		var v *extVisitor
		if info != nil && info.UserID != "" {
			tok, _ := info.Extra[githubTokenExtraKey].(string)
			v = &extVisitor{login: info.UserID, token: tok}
		}
		target := "/mcp"
		if rest != "" {
			target += "/" + rest
		}
		s.proxyExtension(w, r, e, v, "/mcp/x/"+e.Name, target, kindAPI)
	})
	mux.Handle("/mcp/x/", auth.RequireBearerToken(s.auth.verifyToken, &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: s.auth.baseURL() + "/.well-known/oauth-protected-resource",
	})(handler))
}

func visitorOrNil(v extVisitor, ok bool) *extVisitor {
	if !ok {
		return nil
	}
	return &v
}

// proxyKind is how a refusal is said: a problem to a program, a page to a
// person.
type proxyKind int

const (
	kindAPI proxyKind = iota
	kindPage
)

// proxyExtension forwards r to e. The path goes unchanged unless path is
// given (the MCP endpoint's); the query, method and body go as they came.
// Hop-by-hop headers, Cookie, Authorization and every X-Aeman-* header the
// caller sent stay behind; aeman's own identity headers and the forwarded
// host, scheme and prefix go instead.
func (s *Server) proxyExtension(w http.ResponseWriter, r *http.Request, e *extensionEntry, v *extVisitor, prefix, path string, kind proxyKind) {
	// A declared length over the cap is refused before a byte is sent on;
	// a chunked body is cut by limitBody's reader and answered below.
	if r.ContentLength > maxBodyBytes {
		s.refuseTooLarge(w, kind)
		return
	}
	proto := s.publicScheme(r)
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(e.URL)
			if path != "" {
				pr.Out.URL.Path = e.URL.Path + path
				pr.Out.URL.RawPath = ""
			}
			pr.SetXForwarded()
			for k := range pr.Out.Header {
				if strings.HasPrefix(http.CanonicalHeaderKey(k), extension.HeaderPrefix) {
					delete(pr.Out.Header, k)
				}
			}
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Set("X-Forwarded-Proto", proto)
			pr.Out.Header.Set("X-Forwarded-Prefix", prefix)
			s.stampIdentity(pr.Out.Header, e, v)
		},
		// Streamed answers (server-sent events on the MCP endpoint) reach
		// the caller as they are written.
		FlushInterval: -1,
		ModifyResponse: func(resp *http.Response) error {
			dropAemanCookies(resp.Header)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				s.refuseTooLarge(w, kind)
				return
			}
			s.log.Warn("extension unreachable", "extension", e.Name, "path", r.URL.Path, "err", err)
			if kind == kindAPI {
				writeProblem(w, problem(http.StatusBadGateway, "extensionUnavailable", e.Name+" is not answering"))
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(unavailablePage(e.title())))
		},
	}
	rp.ServeHTTP(w, r)
}

func (s *Server) refuseTooLarge(w http.ResponseWriter, kind proxyKind) {
	if kind == kindAPI {
		writeProblem(w, problem(http.StatusRequestEntityTooLarge, "bodyTooLarge", "request body too large"))
		return
	}
	http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
}

// title is what the extension calls itself, else its name.
func (e *extensionEntry) title() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.desc != nil {
		return e.desc.Title
	}
	return e.Name
}

// dropAemanCookies removes every Set-Cookie for a cookie named aeman_*: an
// extension shares aeman's origin, and one that set aeman_session would sign
// the visitor in as someone else.
func dropAemanCookies(h http.Header) {
	set := h.Values("Set-Cookie")
	if len(set) == 0 {
		return
	}
	h.Del("Set-Cookie")
	for _, c := range set {
		name, _, _ := strings.Cut(c, "=")
		if strings.HasPrefix(strings.TrimSpace(name), "aeman_") {
			continue
		}
		h.Add("Set-Cookie", c)
	}
}

// publicScheme is the scheme visitors reach aeman by: the configured public
// origin's when there is one, else the connection's own.
func (s *Server) publicScheme(r *http.Request) string {
	base := s.ext.base
	if base != "" {
		if u, err := url.Parse(base); err == nil && u.Scheme != "" {
			return u.Scheme
		}
	}
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

func unavailablePage(title string) string {
	t := html.EscapeString(title)
	return `<!doctype html>
<meta charset="utf-8">
<title>` + t + ` is unavailable — aeman</title>
<style>
  body { font: 16px/1.5 -apple-system, sans-serif; max-width: 40rem; margin: 4rem auto; padding: 0 1rem; color: #24292f; }
</style>
<h1>` + t + ` is unavailable</h1>
<p>aeman could not reach this module. Try again in a minute; the board itself is <a href="/">here</a>.</p>
`
}

// hostRedirect sends every request on an extension's own host to its pages
// on aeman's origin, so the sign-in and its cookie live on one origin. The
// health probe is left alone: a probe addresses the pod, not the name.
func (s *Server) hostRedirect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := strings.ToLower(r.Host)
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		name, ok := s.ext.hosts[host]
		if !ok || r.URL.Path == "/api/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		prefix := "/x/" + name
		path := r.URL.EscapedPath()
		if path != prefix && !strings.HasPrefix(path, prefix+"/") {
			path = prefix + path
		}
		target := s.ext.base + path
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		// 307: the method and body survive, and nothing is cached for good —
		// the mapping is configuration and may change.
		http.Redirect(w, r, target, http.StatusTemporaryRedirect) //nolint:gosec // the configured base URL, the path kept under /x/<name>
	})
}
