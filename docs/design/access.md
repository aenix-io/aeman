# Access control

A board needs to say who may use it at all, who administers it, which team each person belongs to, and what a team's members may do with the team's cards. This page is the design; the decision and its alternatives are [ADR 0005](../adr/0005-access-control-modelled-on-kubernetes-rbac.md), the storage is in [git-backend.md](git-backend.md) ("The access files") and [plugin-impact.md](plugin-impact.md), and the rules are rows AC1–AC24 of the [behaviour matrix](behavior-matrix.md).

## Two gates

The forge's per-repository rights stay the **outer gate** (G17, G25): a visitor reads the repositories their own token can read and writes those it can write, and nothing here widens that. The **access policy** narrows within it. A board without a policy (no `access/policy.yaml` in the primary) behaves exactly as it did before the policy existed: everyone the forge lets read signs in, sees everything and edits whatever the forge lets them write.

## The model

The model follows Kubernetes RBAC, with a team in the role of a namespace.

- **Resources** are kinds of card, by where a card stands for the team it counts under (its effective team, O3):
  - `team` — a task in work: the Team view, and Carry over;
  - `backlog` — a parked task: the Backlog;
  - `strategy` — a goal, an initiative or an epic, and every card under one at any depth (a review card through its task).

  A task in work under an epic is both `team` and `strategy`; a parked one, `backlog` and `strategy`. A team's roster entry (its sprint-state card) is none of them.
- **Verbs** are `view` and `edit`; `edit` implies `view`. `*` names every resource or every verb in a rule.
- **Roles** are named lists of rules, like a ClusterRole. Two are built in: `viewer` (view on everything) and `editor` (view and edit on everything). A board defines its own in `policy.yaml` (`planner`: edit strategy, view backlog, say) and may not redefine the built-in ones.
- **Bindings** give a login a role in one team, like a RoleBinding with one subject. Being bound is being a member: the team list of the requirement is the set of bindings.
- **Admins** are the cluster-admin binding: an admin may do everything, the policy included.
- **Visibility** is per team: `public` (the default) adds `viewer` for everyone signed in; `private` adds nothing, so a non-member does not see the team at all — neither its cards nor its name on the roster.
- **Sign-in**: with no `signIn` key, everyone the forge admits; with one, only its logins, the admins and every team's members. A binding is a grant nobody would make to someone shut out, so members are admitted without being listed twice.

Deny by default, rules only add, no deny rules: a visitor may do something to a card when any resource the card is grants the verb in the card's team, through their role there or through the team's visibility.

## The decision

`board.CardResources` says what a card is; `board.CardAllowed` decides a verb from the grants per team; `board.Policy.CanCard` wraps them with the admin shortcut. Every decision is taken on the **whole** board, where a card's team and ancestors are known, never on a visitor's projection.

- **Reads** — `board.VisibleTo` projects the board for a login: the cards of readable repositories the policy lets them view, and the teams they may see. REST listings and single cards, the history (projected under today's policy, so a member taken off a private team does not keep reading its past), dependencies named on a card, presence marks and every watch frame go through it or through the same predicate.
- **Writes** — the visibility backend checks `edit` on the card as it stands and, for a change that moves it (team, parent, review link, parking), as it will stand: a move between teams, into the backlog or out from under a plan needs edit on both sides. A new card is checked where it is born. A reorder pins the cards the visitor may not edit, as it already pins the ones in repositories they cannot write.
- **The sprint door** — moving a team's sprint pointer (carry-over, the repair tool) and setting its capacity need `edit` on its `team` resource.
- **The roster** — declaring, renaming, reordering and deleting teams, the customer roster and people's capacities are the admins' once a policy is on.
- **The policy itself** — read and written whole by the admins; while no policy is on, by whoever may write the primary repository (they could write the files with git anyway), so the first save is theirs. A policy that leaves its writer out of the admins is refused (`accessLockout`); the dialog adds its author when it turns the policy on.

A board that is not configured has no policy, and every rule above collapses to the forge's rights: that is the backward-compatibility guarantee, pinned by `TestABoardWithNoPolicyIsOpenAsBefore`.

## The answer the client asks

`GET /api/v1/access/review` (MCP `access_review`) is a SelfSubjectRulesReview: whether a policy is on, whether the caller is an admin and may manage the policy, and for every team they may see their role and the verbs they hold on each resource. The SPA asks it with every full load and does not decide anything itself beyond what a card is (`web/src/access.ts`, mirroring `CardResources`/`CardAllowed` on the shared case table `pkg/board/testdata/access_cases.json`). With it, on every board: the card pane reads as read-only for a card the visitor may not edit, and such a card does not drag and offers no ×, no Take, no status menu, and an owner menu that is shut and says why; an add box (the Team view's, the Backlog's gaps and run heads, the Strategy board's rows and its root row) offers only the teams whose board the visitor may edit, and is not drawn where there is none; Carry over is offered only for teams whose Team view is theirs; a run moves whole or not at all. The Access dialog deletes a board's own role only while nobody is bound to it, and says who still is. Hiding is a courtesy: the server refuses the same things whatever the client draws.

## Change

The policy lives in the cache with the board (ADR 0001) and is replaced whole: by `PUT /access`, by a fetch that brought another replica's commit or a hand-pushed one. Either way every open watch of the board ends with a 410 and each client re-lists under the new rules — a frame cannot say "the set of cards you may see changed", and a re-list is the stream's own recovery (G85). A team rename re-keys the entry in the cache at once; on disk it is stored by the team's id and needs nothing.

## Left out on purpose

- Per-card or per-person grants beyond team membership, deny rules, groups of logins and roles bound board-wide other than admins: the requirement is teams, and additive team roles cover it.
- Notes, links and the card log follow the card's own `edit`/`view`; there is no separate verb for them.
- The policy narrows what this server serves. A person who can push to a repository can still change its files with git, the policy files included; that is why the forge's write right stays the outer gate.
- The local single-user mode applies the policy to its one user like anyone else; it has no reason to configure one.
