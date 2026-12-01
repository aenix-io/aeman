# Deploying aeman (self-hosted, multi-user)

Runs aeman behind Caddy, which terminates TLS with an automatic Let's Encrypt certificate. Each visitor signs in with the forge the board repositories live on — GitHub or GitLab (gitlab.com or self-hosted) — and acts with **their own** token; the server fetches and pushes with its own (`AEMAN_GIT_TOKEN`).

```
browser ──HTTPS──► Caddy (:443, auto-TLS) ──http──► aeman:8765
```

## 1. Register an OAuth application

One forge per instance: register the application at GitHub **or** GitLab and fill in that pair of variables only. On both, the callback is `<AEMAN_BASE_URL>/auth/callback`.

### GitHub — a GitHub App (recommended)

A GitHub App gives both halves at once: the sign-in (its Client ID/secret work in the same OAuth endpoints, and the consent screen shows the app's per-repository permissions instead of `repo` — full access to every private repository the person has), and the **server credential without a PAT** — the server signs a JWT with the app's private key and mints installation tokens, scoped to the repositories the app is installed on, renewed automatically. Nothing to issue by hand, nothing that quietly expires in a `.env` file.

GitHub → the organisation's **Settings** → Developer settings → **GitHub Apps** → **New GitHub App**:

- **Homepage URL:** `https://aeman.example.com`
- **Callback URL:** `https://aeman.example.com/auth/callback`; keep **Expire user authorization tokens** on, and leave **Request user authorization (OAuth) during installation** OFF — aeman starts its own sign-in from its login button, and this option makes GitHub start one after every installation, landing people on the callback out of the blue (the server treats an installation-signed callback as the setup event, but the extra round trip serves nobody)
- **Webhook:** off
- **Setup URL (optional):** `https://aeman.example.com/auth/setup`, with **Redirect on update** checked — after someone installs the app, GitHub sends them back to the board, which, if it was still waiting for that installation, tries the repositories again at once
- **Repository permissions:** **Contents: Read and write**, **Metadata: Read-only** (automatic)
- **Where can this app be installed:** Any account, if boards of other organisations will use it

Give the app a face while you are there: under **Display information** upload [`docs/assets/app-icon.png`](assets/app-icon.png) — the aeman logo rendered at 512×512, the shape GitHub asks for (PNG, at least 200×200) — and pick a badge background (the logo sits on white, so any light colour works).

Generate a **client secret** and a **private key** (a `.pem` download). Then **install the app**: on each organisation the board's repositories live in, choosing those repositories.

The sign-in and the server credential are configured independently: people may sign in through an **OAuth App** (below) while the GitHub App stays the server credential, and the PAT still disappears. The five variables: `AEMAN_GITHUB_CLIENT_ID` / `AEMAN_GITHUB_CLIENT_SECRET` (sign-in), `AEMAN_GITHUB_APP_ID` (the numeric App ID) and `AEMAN_GITHUB_APP_KEY` (the key PEM, or base64 of it — a `.env` file cannot hold a multiline value) or `AEMAN_GITHUB_APP_KEY_FILE` (a path). With the App configured, `AEMAN_GIT_TOKEN*` is not needed; a repository that names its own token keeps it, the App covers the rest.

### GitHub — an OAuth App (the static-token alternative)

GitHub → Settings → Developer settings → **OAuth Apps** → **New OAuth App**:

- **Homepage URL:** `https://aeman.example.com`
- **Authorization callback URL:** `https://aeman.example.com/auth/callback`

Generate a client secret. Keep the **Client ID** and **Client secret** — they become `AEMAN_GITHUB_CLIENT_ID` / `AEMAN_GITHUB_CLIENT_SECRET`. In this mode the sign-in asks for the `repo` scope (a private board repository is invisible to a token without it — and the consent screen therefore offers access to everything private the person has), and the server needs its own PAT: `AEMAN_GIT_TOKEN`, or one per repository.

### GitLab

GitLab → User Settings (or a group's **Settings**, or the **Admin area**) → **Applications** → **Add new application**:

- **Name:** `aeman`
- **Redirect URI:** `https://aeman.example.com/auth/callback`
- **Confidential:** yes
- **Scopes:** `read_user`, `read_api`

Save it. Keep the **Application ID** and **Secret** — they become `AEMAN_GITLAB_CLIENT_ID` / `AEMAN_GITLAB_CLIENT_SECRET`. On a self-hosted GitLab also set `AEMAN_GITLAB_URL` to its base URL (`https://gitlab.example.com`); on gitlab.com nothing more is needed.

## 2. DNS and firewall

- Add a DNS **A record**: `aeman.example.com` → your server IP (DNS-only / not proxied, so Caddy can solve the ACME challenge).
- Open inbound TCP **80** and **443** on the server.

## 3. Configure and run

```sh
git clone https://github.com/aenix-io/aeman.git
cd aeman
cp .env.example .env
# fill AEMAN_REPOS, AEMAN_GIT_TOKEN, AEMAN_BASE_URL, AEMAN_DOMAIN and ONE pair:
#   AEMAN_GITHUB_CLIENT_ID / _SECRET, or
#   AEMAN_GITLAB_CLIENT_ID / _SECRET (+ AEMAN_GITLAB_URL for a self-hosted GitLab)
docker compose up -d --build
```

The compose file builds from this checkout. To run a **published** image instead — every release tag is built for `linux/amd64` and `linux/arm64` and pushed to `ghcr.io/aenix-io/aeman` — drop the `build:` block and name the image: `image: ghcr.io/aenix-io/aeman:latest` (or a version, `:v0.29.4`). Upgrading is then `docker compose pull && docker compose up -d`.

`AEMAN_REPOS` names the board's repositories as `name=url`, comma-separated, the primary first — HTTPS clone URLs on the forge, e.g. `aeman-db=https://github.com/acme/aeman-db.git` or `aeman-db=https://gitlab.com/acme/aeman-db.git`. `AEMAN_GIT_TOKEN` is the server's own credential for them (fetch, push, and the membership checks behind the assignee pickers); it is required in this mode. An **empty** repository becomes a board first, on either forge: `aeman init --repo <url>` — from this directory, `docker compose run --rm aeman init --repo https://gitlab.com/acme/aeman-db.git`. `serve` refuses an unborn remote and names that command.

`AEMAN_GIT_TOKEN` is the server's own credential for all of them. A board whose repositories live in **two organisations** gives each its own instead: `AEMAN_GIT_TOKEN_<NAME>`, named after the domain (upper-cased, anything but a letter or a digit an underscore — `founders` → `AEMAN_GIT_TOKEN_FOUNDERS`). This is what lets each token stay narrow: a fine-grained GitHub token belongs to one organisation, so one token cannot cover repositories in two, and a classic token that could is wider than either repository needs. Pass the variables you use through the compose file's `environment` block.

Caddy issues the certificate on first start (needs DNS + ports 80/443 already in place). Open `https://aeman.example.com`, click **Sign in with GitHub** (or **GitLab**), and you're in.

## Choosing the forge (optional)

`AEMAN_FORGE=github|gitlab` names the forge explicitly. Unset, it follows the primary repository's host: `github.com` → GitHub, a host containing `gitlab` → GitLab, anything else → GitHub unless `AEMAN_GITLAB_URL` is set. A self-hosted GitLab on a host without `gitlab` in its name therefore needs `AEMAN_GITLAB_URL` (or `AEMAN_FORGE=gitlab`, in which case the URL defaults to `https://<host of the primary repository>`).

## Lock to one board (optional)

To pin every visitor to a single project and hide the board picker, set in `.env`:

```sh
AEMAN_OWNER=acme
AEMAN_BOARD=37
AEMAN_LOCK_BOARD=true
```

A user whose token can't read that board sees an access-denied screen rather than the board.

## Sales module (optional)

The sales module (`/sales`; design in [design/sales.md](design/sales.md)) keeps an account-based outreach — target companies, their people, every touch and market signal — in a repository of its own, and hands a company to Pipedrive once someone there answers commercially. It is off until a repository is named:

```sh
AEMAN_SALES_REPO=https://github.com/acme/aeman-sales.git   # a PRIVATE, empty repository; the server writes its first commit
AEMAN_SALES_HOST=sales.aeman.example.com                  # optional: a short name, redirected to <AEMAN_BASE_URL>/sales
AEMAN_PIPEDRIVE_TOKEN=…                                   # optional: Pipedrive → Personal preferences → API
AEMAN_PIPEDRIVE_DOMAIN=acme                               # the <domain>.pipedrive.com subdomain, for links to deals
# AEMAN_PIPEDRIVE_READONLY=1                              # optional: read Pipedrive, never create in it (demo, staging)
# AEMAN_SALES_GIT_TOKEN=…                                 # optional: the server credential for that repository; defaults to the board's
```

Who may use it is the repository's own access list: a visitor whose forge token can read the sales repository sees **Sales** in the board's header and the sales tools in MCP; one who can write there may change it. With a GitHub App as the server credential, install the app on the sales repository too. For the short host name, point its DNS at the same server (Caddy: add it to the site address, `{$AEMAN_DOMAIN}, {$AEMAN_SALES_HOST}`; Helm: `ingress.extraHosts` or `cloudflared.extraHostnames`).

## Notes

- **Who sees what.** A visitor's own token decides per repository. GitHub: the repository's `permissions` — `pull` reads, `push`/`maintain`/`admin` write. GitLab: the project's access level — Reporter (20) reads, Developer (30) and above write; a Guest sees the project but not its board; public and internal projects read for anyone signed in. The assignee pickers list the people who can read the repository: on GitHub each login's collaborator permission, asked with the server token; on GitLab the project's member list (inherited group members included), which also supplies display names and avatars.
- **Sessions & the session store.** `AEMAN_SESSION_FILE` (on the `aeman_sessions` volume) always persists the dynamic MCP client registry. Sessions — the visitors' forge tokens — are written there only when `AEMAN_SESSION_KEY` is set, encrypted with it (AES-256-GCM); then restarts and redeploys keep users signed in and MCP tokens live. Without the key, sessions stay in memory and a restart signs everyone out — no plaintext token ever touches disk either way. Keep the key stable (changing or losing it just signs everyone out) and store it outside the session volume so a leak of that volume alone exposes nothing. GitHub's classic OAuth App tokens don't expire, so a session simply lasts up to 14 days.
- **Scopes:** `AEMAN_SCOPES` overrides what the sign-in asks for; the default is `repo` on GitHub (a GitHub App ignores the parameter — its permissions come from the installation) and `read_user read_api` on GitLab.
- **Cert storage:** the `caddy_data` volume persists issued certificates across restarts.
- **Local single-user mode:** without a client id/secret pair the binary runs as a single-user local tool on the identity of whoever its token belongs to — the forge's token variables, then the OS keychain that `aeman login` writes, then the forge CLI signed in on the machine (`gh` on GitHub, `glab` on GitLab). See [api.md](api.md#aeman-login).
- **Behind Cloudflare Tunnel instead of Caddy?** Drop the `caddy` service, add a `cloudflared` service with your tunnel token, and route the public hostname to `http://aeman:8765`; keep `AEMAN_BASE_URL` pointed at the public HTTPS URL.


## Kubernetes (Helm)

The chart in `charts/aeman` runs the same image as one replica (the board cache and the clones under `/data` have exactly one writer, so the Deployment uses `Recreate` and must not be scaled). Settings come from environment variables, as with Compose: secrets from a Secret you create, plain values from `env`.

```sh
# every AEMAN_* secret, one per line (the same file Compose reads as .env)
kubectl -n aeman create secret generic aeman-env --from-env-file=aeman.env

helm upgrade -i aeman charts/aeman -n aeman \
  --set existingSecret=aeman-env \
  --set persistence.storageClass=replicated \
  --set ingress.enabled=true --set ingress.className=nginx \
  --set ingress.host=aeman.example.com --set ingress.clusterIssuer=letsencrypt-prod
```

`/data` is a PersistentVolumeClaim (kept on uninstall): the shallow clones and the session store. Losing it costs a re-clone and a re-login, never board data. `goMemLimit` sets `GOMEMLIMIT`; keep it under the memory limit.

To publish through a Cloudflare Tunnel instead of an Ingress, put the tunnel's credentials JSON in a Secret under the key `credentials.json` and enable the connector the chart ships:

```sh
kubectl -n aeman create secret generic aeman-tunnel --from-file=credentials.json=<tunnel-id>.json
helm upgrade -i aeman charts/aeman -n aeman --reuse-values \
  --set ingress.enabled=false \
  --set cloudflared.enabled=true --set cloudflared.tunnelId=<tunnel-id> \
  --set cloudflared.hostname=aeman.example.com --set cloudflared.existingSecret=aeman-tunnel
```

Only one connector set may serve a tunnel while you move an instance: stop the old one before the new one starts, or Cloudflare balances requests between the two.
