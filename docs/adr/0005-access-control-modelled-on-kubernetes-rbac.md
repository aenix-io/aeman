# ADR 0005 — Access control is modelled on Kubernetes RBAC, inside the forge's rights

**Status:** accepted · 2026-12-01

## Decision

A board may carry an access policy, stored as roster files in its primary repository (`access/policy.yaml`, `access/teams/<team-id>.yaml`). The policy is Kubernetes RBAC with a team for a namespace: roles are named lists of rules granting verbs (`view`, `edit`) on resources (`team`, `backlog`, `strategy` — where a card stands for its team), a team binds its members to roles, admins are the cluster-admin binding, a team is public (every signed-in visitor holds `viewer` there) or private, and a sign-in allowlist decides who may use the board at all. Nothing is allowed unless a rule allows it, and rules only add.

The policy narrows inside the forge's per-repository rights, which stay the outer gate. A board without `access/policy.yaml` is exactly as open as before.

The server decides everything — REST, MCP and every watch frame through the one visibility backend and its subscription predicates — and answers a client's "what may I do" with `GET /access/review`, a SelfSubjectRulesReview. The frontend asks that answer and mirrors only what a card is for access (a case table shared with `pkg/board`), to hide what the server would refuse.

## Why

The maintainers asked for who may sign in, team membership, a global admin, view/edit rights per team on the Team view, the Backlog and the Strategy board, and public or private teams — "enough for a start". Each of these is a sentence in RBAC's vocabulary, and RBAC is the model the people who run aeman next to Kubernetes already think in: an additive set of rules is easy to reason about ("what does this binding give?") where deny rules and per-card exceptions are not, and a review endpoint is how a UI avoids re-deciding rules it would get subtly wrong.

Storing the policy in git, in the roster style, follows from the storage decision: the repositories are the only store, an external writer can produce the files from the documented format, the history of who granted what is the commit log, and a rebase merges the files field by field like every other roster file. Keeping it in the primary only means a secondary repository's writers cannot grant themselves anything; storing team entries by id means a rename changes nothing on disk.

Narrowing inside the forge's rights rather than replacing them keeps the one guarantee the forge gives — a token that cannot write a repository cannot write it here — and makes the policy safe to get wrong: at worst it is as open as the forge says.

ADR 0001 holds: the policy lives in the cache with the board and is replaced whole. Because a policy change can change what every visitor may see, and no watch frame expresses "your set of cards changed", a change ends every open watch with a 410 and clients re-list — the stream's existing recovery (G85). ADR 0002 holds: the Access dialog, the REST routes and the MCP tools (`access_review`, `get_access`, `set_access`) are the same three things. ADR 0003 and 0004 hold: the routes and their problem codes (`signInRefused`, `accessLockout`, `invalidPolicy`, `accessUnsupported`) are in `api/openapi.yaml` and the server interface is generated from it.

## Consequences

- Every write door of the visibility backend checks the policy as well as the repository; a new door that forgets is a hole the way a missing repository check was (G25), and tests pin each kind of door (cards, moves, the sprint door, the roster, the policy).
- Reads are projected by `board.VisibleTo`, which keeps the policy on the projection so a write is decided off the policy its read was; the policy is shared between copies of a board and must never be mutated in place (`detached` exempts it for that reason; a rename builds a new one).
- The watch groups subscribers by rights AND login once a policy is on, so a board with a policy builds roster frames per visitor rather than per repository set.
- Roster writes (teams, customers, capacities) become the admins' under a policy: deny by default reaches the board's configuration, not only its cards.
- A person who can push to the primary can rewrite the policy with git. That is not a hole in the design but its boundary, stated in `docs/design/access.md`: the policy decides what this server serves.
