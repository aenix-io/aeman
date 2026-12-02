# ADR 0006 — Modules beyond the board are extensions behind aeman's proxy

**Status:** accepted · 2026-12-01

## Decision

A module that is not the board itself — the sales module is the first — runs as a separate service, an *extension*, and aeman shows it as part of itself. aeman proxies `/x/<name>/…`, `/api/x/<name>/…` and `/mcp/x/<name>` to it, signs the visitor into every forwarded request with an HMAC-SHA256 header the extension verifies, offers a header link to each extension the visitor may read, and redirects an extension's own host name to its pages on aeman's origin. aeman's core holds the mechanism only: no extension's domain, storage, routes or tools live in this repository. The wire contract is [docs/design/extensions.md](../design/extensions.md); the identity codec is the public package `pkg/extension`.

The rules aeman keeps at its own door apply to extension traffic as well: the body cap, the cross-site origin check (extended to the extension's pages, since they are signed into too), the unclean-path refusal and the setup gate. What aeman never passes on is its own credentials (`Cookie`, `Authorization`) and anything a caller wrote under `X-Aeman-*`. The forge token is passed on only to extensions configured to receive it.

## Why

The sales module was first written inside aeman (PR #360: `pkg/sales`, `internal/sales`, `/api/sales`). That put a second domain, a second private repository and a third-party client into a binary whose design is one board over git repositories, and every change to it was a change to aeman's release. The module needs four things from aeman — who the visitor is, aeman's address, a place in the header and aeman's MCP sign-in — and none of them requires sharing a process. A proxy with a signed identity provides all four with a contract small enough to reimplement in any language, and it keeps aeman's surface what [ADR 0002](0002-api-mirrors-the-frontend.md) and [ADR 0003](0003-openapi-spec-is-the-rest-contract.md) describe.

The identity is signed rather than looked up because the extension then needs nothing from aeman at request time: no session store, no callback, no token introspection. A minute's lifetime absorbs clock skew between the hosts and keeps a captured header nearly worthless; the audience claim makes one extension's header worthless at another. One key is shared by every extension, since an extension is deployed by the same operator as aeman; an extension that must be isolated from the others gets an aeman of its own.

The header link is decided by asking the extension, because only the extension knows its access rules (the sales module's is the visitor's right on a private repository of its own). The answer is cached for two minutes so the board's bootstrap does not become as slow as the slowest extension, and it is a convenience only: an extension enforces access on every request itself.

## Consequences

- `/api/x/…` is outside `/api/v1` and outside `api/openapi.yaml`; an extension documents its own API. The one thing the document gains is the problem code `extensionUnavailable`, because `Problem.code` is a closed enum over everything the package writes.
- An extension shares aeman's origin, so aeman strips any `Set-Cookie` an extension sends for an `aeman_*` cookie. Everything else an extension's pages do (scripts, storage, other cookies) runs with the trust of aeman's origin, so an extension is a component the operator trusts like aeman itself, not a third-party plugin.
- A server without `AEMAN_EXTENSIONS` serves exactly what it did before; the routes, the page-origin check and the `extensions` key of `/api/config` exist only when extensions are configured.
- `/mcp/x/<name>` exists only in the OAuth mode, like `/mcp`. A single-user server proxies pages and the API, signing for the owner of its credential.
- The in-tree sales module (PR #360) is superseded before it merged: its code moves to a repository of its own and talks to aeman only through this contract.
