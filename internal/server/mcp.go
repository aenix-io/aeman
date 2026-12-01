package server

import (
	"github.com/aenix-io/aeman/internal/sales"

	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aenix-io/aeman/pkg/boardservice"
	"github.com/aenix-io/aeman/pkg/gitstore"
	"github.com/aenix-io/aeman/pkg/mcpserver"
)

// mcpTokenCtxKey carries the caller's GitHub token down to the tool handlers'
// ResolveToken seam. The streamable transport delivers TokenInfo on the
// per-request Extra (not on the handler context), so a receiving middleware
// bridges it onto the context the tools actually run with.
type mcpTokenCtxKey struct{}

// mcpLoginCtxKey carries the caller's GitHub login (the verified TokenInfo's
// UserID) to the ResolveLogin seam, so the default list can scope to their own
// Me board without a round-trip.
type mcpLoginCtxKey struct{}

// registerMCP mounts the MCP streamable HTTP transport at /mcp, guarded by the
// bearer-token middleware so unauthenticated callers get a 401 carrying the
// protected-resource metadata URL. It is only mounted in OAuth mode.
//
// The SDK's DNS-rebinding guard is off here. It rejects a request that
// arrives on a loopback address with a non-loopback Host, which is exactly
// what every request looks like behind a proxy on the same host (cloudflared,
// Caddy, a sidecar): the client got its token and then a 403 on every call.
// The guard protects an UNAUTHENTICATED local server from a page that rebinds
// a hostname to 127.0.0.1; this endpoint answers nothing without a bearer
// token, which such a page does not have.
//
// The transport is stateless (G86): every request stands on its own, with no
// session id. That is what MCP 2026-07-28 is — server/discover, then
// tools/list — and a session-keeping transport does not offer that version
// at all, so ChatGPT's connector signed in and then failed to discover the
// tools. Clients of the 2025 initialize handshake connect as before; nothing
// here pushes to a client, so the GET stream a session would keep has
// nothing to carry.
func (s *Server) registerMCP(mux *http.ServeMux) {
	handler := mcp.NewStreamableHTTPHandler(s.mcpServerForRequest, &mcp.StreamableHTTPOptions{
		DisableLocalhostProtection: true,
		Stateless:                  true,
	})
	protected := auth.RequireBearerToken(s.auth.verifyToken, &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: s.auth.baseURL() + "/.well-known/oauth-protected-resource",
	})(handler)
	mux.Handle("/mcp", protected)
	mux.Handle("/mcp/", protected)
}

// mcpServerForRequest builds the aeman MCP server for an HTTP MCP session. The
// ResolveToken seam pulls the caller's GitHub token from the request context, so
// every tool call runs against GitHub with that user's own token.
func (s *Server) mcpServerForRequest(*http.Request) *mcp.Server {
	srv := mcpserver.New(mcpserver.Config{
		Board:        s.gitBoard(),
		Lock:         true,
		Version:      s.opts.Version,
		ResolveLogin: resolveLoginFromContext,
		// The one shared store, as the caller may use it: identity and
		// rights ride the context, the push credential is the server's.
		Backend: s.visibleBE,
	})
	if m := s.sales.Load(); m != nil {
		sales.AddTools(srv, m.svc, s.salesWho)
	}
	srv.AddReceivingMiddleware(injectGitHubToken, s.injectRights, stampMCPAction(s.gitBE))
	return srv
}

// stampMCPAction groups the writes of one MCP tool call into a single commit,
// the way actionMiddleware does for an /api/v1 request. Without it a fan-out
// tool (rename_scope across N cards, carry_over) ran one backend setter per
// card, and each became its own commit with its own full-board re-read: an
// agent loop wrote tens of thousands of commits into the history in minutes
// (finding: MCP commit flooding). A read-only call holds an id with no writes
// behind it, which is released as a no-op.
func stampMCPAction(be *storeBackend) func(mcp.MethodHandler) mcp.MethodHandler {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if be == nil || method != "tools/call" {
				return next(ctx, method, req)
			}
			// Every tool, reads included: an agent has no banner, and with
			// the sync stopped a read answers from a board nobody updates.
			if err := be.refuseLost(); err != nil {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil
			}
			id := gitstore.NewID(time.Now())
			name := "mcp"
			if c, ok := req.(*mcp.CallToolRequest); ok && c.Params != nil {
				name = "mcp:" + c.Params.Name
			}
			ctx = withAction(ctx, id, name)
			be.holdAction(id)
			defer be.releaseAction(id)
			return next(ctx, method, req)
		}
	}
}

// injectRights resolves the MCP caller's domain rights from the token and
// login injectGitHubToken placed on the context — the same decision the
// HTTP accessMiddleware makes for a browser visitor.
func (s *Server) injectRights(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if s.access != nil {
			tok, _ := ctx.Value(mcpTokenCtxKey{}).(string)
			login, _ := ctx.Value(mcpLoginCtxKey{}).(string)
			if tok != "" || login != "" {
				rights, err := s.access.rights(ctx, tok, login)
				if err != nil {
					return nil, fmt.Errorf("access could not be decided: %w", err)
				}
				ctx = withRights(ctx, rights)
			}
		}
		return next(ctx, method, req)
	}
}

// injectGitHubToken copies the GitHub token from the request's verified
// TokenInfo onto the handler context, where ResolveToken can read it.
func injectGitHubToken(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if extra := req.GetExtra(); extra != nil && extra.TokenInfo != nil {
			if tok, ok := extra.TokenInfo.Extra[githubTokenExtraKey].(string); ok && tok != "" {
				ctx = context.WithValue(ctx, mcpTokenCtxKey{}, tok)
			}
			if extra.TokenInfo.UserID != "" {
				ctx = context.WithValue(ctx, mcpLoginCtxKey{}, extra.TokenInfo.UserID)
				// Attribute activity events recorded by this call's mutations.
				ctx = boardservice.WithActor(ctx, extra.TokenInfo.UserID)
			}
		}
		return next(ctx, method, req)
	}
}

// resolveLoginFromContext is the MCP ResolveLogin seam for the HTTP transport:
// the caller's login is the verified session's UserID, injected above.
func resolveLoginFromContext(ctx context.Context) (string, error) {
	login, _ := ctx.Value(mcpLoginCtxKey{}).(string)
	if login == "" {
		return "", errors.New("no authenticated login for this MCP request")
	}
	return login, nil
}
