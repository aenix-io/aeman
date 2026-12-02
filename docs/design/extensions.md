# Extensions: the contract as implemented

An extension is a separate service that aeman shows as part of itself: under aeman's sign-in, at aeman's address, in aeman's header and behind aeman's MCP endpoint. aeman's core knows nothing of what an extension does, and the extension knows nothing of aeman's board. The decision and its reasons are [ADR 0006](../adr/0006-extensions.md); this document is the wire contract an extension is written against, including every point the original specification left open. The sales module is the first extension.

The code lives in `internal/server/extensions.go` (the proxy, discovery, the access cache, the host redirect), `pkg/extension` (the identity codec, importable by an extension written in Go), `cmd/aeman/extensions.go` (the environment) and `web/src/extensions.ts` (the header links). The tests in `internal/server/extensions_test.go` and `pkg/extension/extension_test.go` spell out each rule below; the behaviour matrix lists them as X1–X10.

## Configuration

All four settings are environment variables of `aeman serve` and have no flags, so the HMAC key never appears in a process listing.

| Variable | Shape | Meaning |
| --- | --- | --- |
| `AEMAN_EXTENSIONS` | `name=url,…` | The extensions. A name matches `[a-z][a-z0-9-]*` and appears once; the URL is absolute `http` or `https`, without a query, fragment or user info, and may carry a base path (a trailing slash is dropped). The order is the order of the header links. |
| `AEMAN_EXTENSION_SECRET` | text | The HMAC key shared with every extension, at least 32 characters (`openssl rand -hex 32`). Required when there are extensions. An extension that needs a key of its own needs an aeman of its own. |
| `AEMAN_EXTENSION_HOSTS` | `host=name,…` | Optional. Every request on that host (case-insensitive, any port) is redirected to `<AEMAN_BASE_URL>/x/<name>/…`, so the sign-in and its cookie stay on one origin. Requires `AEMAN_BASE_URL`. |
| `AEMAN_EXTENSION_TOKENS` | `name,…` | Optional. The extensions that receive the visitor's forge token. |

Without `AEMAN_EXTENSIONS` nothing is configured and the server behaves exactly as before: `/x/…` and `/api/x/…` remain client routes of the board's single-page application, `/api/config` carries no `extensions` key, and no page path is origin-checked. Hosts or tokens given without a list, a host or token naming an extension that is not listed, a short or missing secret, a malformed entry and a duplicate name are all refused at start with a message naming the variable.

## Paths

| aeman path | forwarded to | what |
| --- | --- | --- |
| `/x/<name>/…` | `<url>/x/<name>/…` | The extension's pages and assets (its own single-page application with base `/x/<name>/`). |
| `/x/<name>` | — | Redirected (301) to `/x/<name>/`, keeping the query. |
| `/api/x/<name>/…` | `<url>/api/x/<name>/…` | Its REST API. |
| `/mcp/x/<name>` | `<url>/mcp` | Its MCP endpoint behind aeman's OAuth. A further path, `/mcp/x/<name>/rest`, goes to `<url>/mcp/rest`. |

The path and query are forwarded unchanged, with the method and body. Before a request leaves aeman, its own rules apply:

- A body over 8 MiB is refused with 413 (`bodyTooLarge` problem on the API and MCP, plain text on pages). A declared length over the cap never reaches the extension; a chunked body is cut at the cap.
- A state-changing request (`POST`, `PUT`, `PATCH`, `DELETE`) whose `Origin` is another site is refused with 403 `crossSiteBlocked`, on `/api/x/…` **and on `/x/…`**: aeman signs the visitor into page requests too, so a cross-site form posted to a page would otherwise act with the visitor's identity. A request without `Origin` (a script) passes, as everywhere in aeman.
- A path with an empty, `.` or `..` segment under `/api/` is a 404 `unknownRoute` and is never forwarded.
- `/api/x/<name>` for a name that is not configured is a 404 `unknownRoute` problem; `/x/<name>/` for such a name is the board's single-page application, as it was before extensions existed; `/mcp/x/<name>` for such a name is a 404 after the bearer check.
- While the server waits for its GitHub App to be installed (the setup page), extension paths get the setup page like every other path.

Hop-by-hop headers are dropped. `Cookie` and `Authorization` are not forwarded, so the extension never sees aeman's session or bearer token. Every incoming header whose name begins with `X-Aeman-` is removed, and so are incoming `X-Forwarded-*` and `Forwarded` headers.

The answer comes back as the extension wrote it, streamed (server-sent events reach the caller as written), with one exception: a `Set-Cookie` for a cookie whose name begins with `aeman_` is removed. The extension shares aeman's origin, and a cookie named `aeman_session` would sign the visitor in as someone else; cookies under any other name pass.

## Identity

On every forwarded request aeman sets:

- `X-Aeman-Identity: <payload>.<signature>`. The payload is base64url without padding of the JSON `{"login":"tym83","name":"Timur Tukaev","exp":1800000060,"aud":"sales"}`; the signature is base64url without padding of HMAC-SHA256 over the payload's base64 text, keyed with `AEMAN_EXTENSION_SECRET`. `exp` is 60 seconds ahead, in unix seconds. `name` is the display name the forge gives for the login, and an empty string when it gives none. An anonymous visitor gets no identity header, and the extension decides whether its page is public or answers 401.
- `X-Aeman-Forge-Token: <token>`, only for an extension listed in `AEMAN_EXTENSION_TOKENS`, and only when the visitor is known.
- `X-Aeman-Forge: github|gitlab` and `X-Aeman-Forge-Host: github.com` (the host of the board's primary repository), on every request, anonymous ones included.
- `X-Forwarded-For`, `X-Forwarded-Host` (the host the visitor used), `X-Forwarded-Proto` (the scheme of `AEMAN_BASE_URL` when set, otherwise that of the connection) and `X-Forwarded-Prefix` (`/x/<name>` on pages and the API, `/mcp/x/<name>` on MCP).

Who the visitor is depends on the mode. In the OAuth mode it is the person of the session cookie on pages and the API, and the person of the bearer token on MCP; the forge token is that session's. On a single-user server it is whoever the server's credential belongs to, the same person the board shows as signed in, and the forge token is that credential.

The extension verifies the signature in constant time, `aud` equal to its own name, `exp` strictly in the future and a non-empty `login`, and answers 401 otherwise. In Go this is `extension.Verify(secret, header, name, time.Now())` from `github.com/aenix-io/aeman/pkg/extension`, which also names the header constants and the descriptor and access shapes.

## MCP

`/mcp/x/<name>` exists only in the OAuth mode, like `/mcp`. It is guarded by the same bearer check, accepts the same tokens and answers a missing or unknown token with the same 401, whose `WWW-Authenticate` points at aeman's protected-resource metadata (`<base>/.well-known/oauth-protected-resource`, resource `<base>/mcp`). An MCP client therefore signs in to aeman once and reaches both aeman's tools and an extension's. The bearer token is not forwarded; the extension sees the identity headers instead. The protocol's own headers (`Mcp-Session-Id`, `Mcp-Protocol-Version`, `Accept`) pass unchanged.

## Discovery and the header link

`GET <url>/.well-known/aeman-extension`, unauthenticated, answers `{"name":"sales","title":"Sales","entry":"/x/sales/"}`. aeman asks every extension at start and every five minutes after, all of them side by side, with a three-second timeout. A descriptor is believed only about its own extension:

- a `name` other than the configured one, an answer other than 200 or a body that is not JSON counts as not answering;
- an empty title becomes the name, and a title is cut at 64 characters;
- an `entry` that does not begin with `/x/<name>/` becomes `/x/<name>/`, so a descriptor cannot point aeman's header off the site.

An extension that does not answer is shown to nobody until it does, and an extension that stops answering is hidden at the next refresh. The proxy does not depend on discovery: requests to an undiscovered extension are still forwarded.

For each discovered extension, `/api/config` asks `GET <url>/api/x/<name>/access` with the identity headers and expects `{"read":true,"write":false}`. The checks for one visitor run side by side with the same timeout. An answer is cached per extension and login for two minutes; a failed check (a timeout, a status other than 200, a body that is not JSON) counts as "no" and is cached for thirty seconds, so a dead extension neither slows every page load nor stays hidden long after it is back. An anonymous visitor is asked about nobody.

`/api/config` then carries `extensions: [{"name","title","href"}]`, the extensions whose answer was `read: true`, in the configured order. The key is absent on a server without extensions, for an anonymous visitor and when the list is empty. The board's header draws one link per entry beside Search and repeats the check that `href` begins with `/x/<name>/`. The link is only a convenience: the extension enforces its own access on every request.

## Errors

An extension answers its own errors as RFC 9457 problems, like aeman, and they pass through unchanged. When aeman cannot reach the extension (connection refused, a timeout, a broken answer) it answers 502: a problem with code `extensionUnavailable` on `/api/x/…` and `/mcp/x/…`, and a short HTML page naming the module on `/x/…`. `extensionUnavailable` is part of the `Problem.code` enum in `api/openapi.yaml`, because the problem shape is shared by every `/api` answer, even though the `/api/x/…` routes themselves are not part of `/api/v1` or its document.
