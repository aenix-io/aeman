# Sales: account-based outreach next to the board

aeman's sales module is a workspace for slow, methodical account work: a list of
target companies (a "Dream 100", system integrators, the foundations a vendor
needs to be known at), the people in them, every touch we made with those people
and every reaction we got, and the market signals that tell us when to speak.
It sits beside the planning board in the same binary and the same sign-in, keeps
its data in its own private git repository, and hands a company over to
Pipedrive only once a person there has answered commercially. A second tab reads
Pipedrive back and shows how the pipeline moves.

The module is off unless a sales repository is configured; a board without it
looks exactly as before.

## The method it encodes

1. **Collect the people.** Companies and contacts come in from Apollo (a CSV
   export, or an agent calling the `sales_import` tool with what the Apollo MCP
   returned). Nobody is messaged at this point.
2. **Warm up in public.** For weeks we comment on a person's posts, show up in
   the same threads, comment on the company's posts. Every such touch is logged
   by hand in a click; so is every reaction they give back (a like or a reply
   to our comment). Nothing here is automated: the touches are a person's own.
3. **Connect when it is earned.** A person becomes *ready to connect* once we
   have made enough public touches and they have reacted enough times
   (thresholds in `sales.yaml`, three and one by default). Only then is the
   connection request sent — and the public presence goes on after it.
4. **Speak when there is a reason.** A connected person gets an offer when a
   reason appears: their own post or talk, news from their company, or an event
   of ours coming up. The module lists those reasons per person.
5. **Invite them in.** A connected person is invited on our podcast or into our
   media (an interview, a guest article). Accepting makes them a *guest* — a
   stage of its own: a relationship strong enough for a conversation about
   their infrastructure. The module suggests the invitation a week after the
   connection when nothing else is due.
6. **Pipedrive only after a commercial answer.** A company stays here until a
   person in it books a meeting or answers commercially. Then one button
   creates the organisation, the chosen people and a deal in Pipedrive, with
   the history attached as a note. Before that moment the button is disabled
   and says why.
7. **People who leave stay with us.** When a person leaves a tracked company,
   they move to *Alumni* with their history, and the work with them goes on.

A weekly rhythm keeps the list fresh: every working day a batch of 20–30
companies is due (all of them once a week). An agent researches the batch —
company news, hiring, funding, leadership changes, talks, podcasts and articles
by their key people — through the MCP tools, and a person walks the same
companies' people on LinkedIn by hand.

## Storage

One private git repository (`--sales-repo`, `AEMAN_SALES_REPO`), separate from
the board's: contact data does not belong next to an open-source team's cards,
and the access rule is the repository's own (see Access). Every write is one
commit authored by the person who made it; the server pushes in the background
and, on a rejected push, fetches and replays its commits onto the remote tip
(the board's `gitstore.Rebase`; a sales file is replaced whole, the last writer
wins per file).

```
sales.yaml                          settings: thresholds, batch size, research rules, Pipedrive targets
companies/<id>.yaml                 one company
people/<id>.yaml                    one person (current company, alumni flag, employment history)
touches/<yyyy>/<mm>/<id>.yaml       one interaction: ours or theirs
signals/<yyyy>/<mm>/<id>.yaml       one market signal or public appearance
events/<id>.yaml                    one event of ours (webinar, conference, meetup)
```

Ids are ULIDs. Files are YAML with snake_case keys; unknown keys are kept on
rewrite, so a newer writer's fields survive an older server. An empty remote is
initialised by the server with `sales.yaml` holding the defaults.

## Model

### Company

`name`, `domain`, `linkedin`, `segment` (`dream100`, `integrator`,
`foundation`, `industry`, `science`, `other`), `tier` (1–3), `owner` (login), `tags`, `notes`,
`apollo_id`, `parked` (taken out of the rotation without deleting), the two
dates of the weekly pass — `researched_at` (the agent's research, with
`research_note`) and `people_checked_at` (the manual LinkedIn pass) — and
`pipedrive` (`org_id`, `deal_id`, `pushed_at`, `pushed_by`) once handed over.

### Person

`name`, `title`, `company_id` (a tracked company) or `employer` (free text when
the current employer is not tracked), `role` in the buying centre (`champion`,
`decision_maker`, `technical`, `influencer`, `user`, `other`), `linkedin`,
`email`, `location`, `apollo_id`, `owner`, `notes`, `alumni`, and `history` —
the companies they left (`company_id`, `company_name`, `title`, `until`).

### Touch

One interaction with a person (or a company page): `at` (a day), `kind`,
`person_id` (optional for company-page touches), `company_id`, `by` (login),
`url`, `note`. The kinds:

| Kind | Side | Counts as | Moves the person to |
| --- | --- | --- | --- |
| `comment_post` — commented on their post | ours | public touch | warming |
| `same_thread` — commented in the same thread | ours | public touch | warming |
| `comment_company_post` — commented on the company's post | ours | public touch (company) | warming (if a person is named) |
| `like` — liked or reposted their post | ours | public touch | warming |
| `email` — wrote an email | ours | public touch | warming |
| `met` — met in person (event, call) | both | public touch and reaction | warming |
| `reacted` — they liked or answered our comment | theirs | reaction | warming |
| `engaged` — they commented on our post, viewed the profile, followed | theirs | reaction | warming |
| `connect_sent` — connection request sent | ours | — | invited |
| `connect_accepted` — they accepted | theirs | — | connected |
| `message` — a direct message (keeping in touch) | ours | — | — |
| `offer` — a direct message with a proposal | ours | — | pitched |
| `replied` — they answered a message | theirs | reaction | replied |
| `meeting` — a meeting is booked | theirs | — | commercial |
| `commercial_reply` — asked for pricing, a proposal, a trial | theirs | — | commercial |
| `podcast_invite` / `media_invite` — invited on our podcast or into our media | ours | — (answers a reason, like a message) | — |
| `podcast_accepted` / `media_accepted` — they agreed | theirs | reaction | guest |
| `podcast_recorded` / `media_published` — the episode or piece is done | both | reaction | guest |

### Signal

A market signal or a public appearance: `at`, `company_id`, `person_id` (or
`person_name` for a key person we do not track), `category` (`news`, `funding`,
`hiring`, `leadership`, `product`, `partnership`, `event`, `post`,
`appearance`, `other`), `format` for appearances (`talk`, `podcast`, `article`,
`webinar`, `interview`, `video`), `venue`, `title`, `url`, `summary`,
`relevance` (1 low – 3 high), `source` (`agent` or `manual`), `by`. A signal
with a URL already on record for that company is a duplicate and is skipped —
which is what lets an agent re-run a batch safely.

### Event

An event of ours: `name`, `date`, `end_date`, `location`, `url`, `topics`,
`notes`. An upcoming event is a reason to write to connected people.

## Derived state

Nothing below is stored; the server derives it on every read, so a touch logged
by hand, by an agent or by an edit of the repository all lead to the same
picture. The client draws what the server derived and mirrors no rule.

**Person stage** is the furthest milestone the person's touches reach:
`cold` (no touch) → `warming` → `ready` → `invited` → `connected` → `guest` →
`pitched` → `replied` → `commercial`. `ready` is `warming` with at least
`connect_after_touches` public touches of ours and `connect_after_reactions`
reactions of theirs. A later milestone never goes back: a `like` after
`connect_accepted` leaves the person connected.

**Quiet days** are the days since the person's latest touch of either side;
none for a person never touched. A touched person whose quiet days reach
`stale_days` (14) is *gone quiet*, unless their company is parked.

**Offer reasons** apply to a person at `connected`, `pitched` or `replied`
(not `commercial`, not at a parked company): a signal naming them, or a signal
of their company with relevance 2 or higher, dated within `offer_window_days`
(14) and after our latest `offer` or `message` to them; or one of our events
starting within `event_lookahead_days` (30) when nothing has been sent to them
since that event was added.

**Attention** is what wants doing, most urgent first — the rings of the map
and a filter of the lists. A person: `push` (a commercial answer and the
company not yet in Pipedrive), `write` (a reason to write), `connect` (ready to
connect), `invite_guest` (connected for a week or more, never invited, no
reason pending), `quiet`. A company: `push` (may be pushed), `news` (news of
relevance 2 or more within the offer window, newer than the company's latest
touch), `research` (a pass is due), `quiet` (its latest touch is `stale_days`
old and it is not in Pipedrive). A parked company and its people want nothing.

**Company stage**: `parked` if parked; `pipedrive` once pushed; otherwise the
furthest stage among its current people — `commercial`, then `conversation`
(pitched or replied), `connected` (invited or connected), `warming` (warming or
ready, or a company-page touch) — and `research` when nothing has happened yet.

**Can push**: the company is not a foundation, has not been pushed, and at
least one of its current people is `commercial`. Otherwise the reason is given
in words.

**Today's batch**: a company (not parked) is *due* when either pass
(`researched_at`, `people_checked_at`) is missing or older than
`research_cycle_days` (7). The batch is every company with a pass made today,
then the due ones, oldest pass first (never first), up to `batch_size`
(default: a fifth of the active companies, at least 20 and at most 30, so the
whole list turns over in a working week).

## Progress

A stage is derived from touches, so any past week is re-derivable exactly:
`BuildProgress` replays the log to the end of each of the last weeks (twelve by
default) for a segment, or all of them, and gives per week the people and
companies by stage as the week ended, the week's activity (public touches,
reactions, requests sent and accepted, guest invitations and acceptances,
offers, replies, meetings, hand-overs — a hand-over counts in the week of its
`pushed_at`) and how many people moved up. With it come the segment now (the
company funnel from engaged to Pipedrive, research passes on schedule) and this
week's pace against `weekly_targets` in `sales.yaml`: what is done, the target,
and the share of it expected by today (working days begun, of five).

## Pipedrive

`AEMAN_PIPEDRIVE_TOKEN` (an API token) and `AEMAN_PIPEDRIVE_DOMAIN` (the
company subdomain, for links) switch the integration on. `AEMAN_PIPEDRIVE_READONLY=1`
keeps it to reading — the dashboard works, the hand-over is refused — for a
demo or staging server pointed at the real account.

**Push** creates (or finds by exact name) the organisation, creates the chosen
people with their email, and a deal titled `<Company> — <deal_title_suffix>` in
the pipeline and stage `sales.yaml` names (Pipedrive's default when it names
none), with a note listing the company's signals and every touch. The ids are
written back to the company file; the company leaves the rotation as
`pipedrive`.

**The pipeline tab** reads pipelines, stages and every deal not deleted, cached
for five minutes, and derives (in `pkg/sales`, pure):

- open pipeline value and count, weighted value (deal probability, else the
  stage's), and the open value thirty days ago — deals created before then that
  were still open then;
- new pipeline: value and count created in the last 30 days against the 30
  before, and per week for 12 weeks;
- won and lost per month for six months, the win rate over 90 days, the average
  days from creation to a win;
- churn: deals lost in the last 30 days with their reasons, and open deals past
  their expected close date;
- the forecast: open value and weighted value by expected close month (overdue,
  the next six months, later, undated);
- the stage of every pipeline: count, value, weighted value;
- movement: deals whose stage changed in the last seven days;
- the deals that came from this module and where they stand now.

Values in other currencies are converted with the `fx` table of `sales.yaml`
(units of the report currency per unit of the other); a currency missing from
it is counted at par and flagged.

## Access

In the multi-user deployment a visitor sees the module when their own forge
token can read the sales repository and may write to it when it can write
there; a single-user local server opens it to its one user. The board's own
rights are not consulted: a sales seat and a board seat are separate grants.

## Address

The module lives at `/sales` of the board's address. `AEMAN_SALES_HOST`
(for example `sales.aeman.example.com`, pointed at the same server) redirects
every request on that host to `/sales` on the board's base URL, so the short
name works while the sign-in stays on one origin.

## REST: `/api/sales`

All bodies are JSON. Errors are `application/problem+json` like the board's.

| Route | What it does |
| --- | --- |
| `GET /api/sales/state` | everything the UI draws: settings, companies, people, touches, signals, events, the derived fields and today's lists |
| `POST /api/sales/companies`, `PATCH /api/sales/companies/{id}`, `DELETE …` | create, edit, delete a company (delete also removes its touches and signals; its people become untracked) |
| `POST /api/sales/companies/{id}/pass` | mark a pass made today: `{"research": true, "note": "…"}` or `{"people": true}` |
| `POST /api/sales/companies/{id}/push` | hand over to Pipedrive: `{"person_ids": […]}` |
| `POST /api/sales/people`, `PATCH /api/sales/people/{id}`, `DELETE …` | create, edit, delete a person |
| `POST /api/sales/people/{id}/move` | the person left: `{"company_id": …}` or `{"employer": "…", "title": "…"}`; without a tracked company they become alumni |
| `POST /api/sales/touches`, `DELETE /api/sales/touches/{id}` | log or undo a touch |
| `POST /api/sales/signals`, `PATCH`, `DELETE /api/sales/signals/{id}` | record, edit, delete a signal |
| `POST /api/sales/events`, `PATCH`, `DELETE /api/sales/events/{id}` | our events |
| `PATCH /api/sales/settings` | thresholds, research rules, Pipedrive targets |
| `POST /api/sales/import` | `{"csv": "…", "segment": "dream100", "tier": 1, "dry_run": true}` — Apollo company or people export; the dry run returns what would be created, updated or skipped |
| `GET /api/sales/progress` | the progress report: `?segment=dream100&weeks=12` (no segment: all) |
| `GET /api/sales/pipeline` | the Pipedrive report (`?refresh=1` skips the cache) |

## MCP

The board's MCP endpoint gains these tools when the module is on and the caller
may read the sales repository:

- `sales_today` — today's batch and lists: who is ready to connect, who has a
  reason for an offer, who has gone quiet;
- `sales_research_batch` — the companies due for research with their people,
  the URLs already on record and the research rules from `sales.yaml`;
- `sales_add_signals` — record signals and appearances in bulk (duplicates by
  URL are skipped);
- `sales_mark_researched` — close the research pass for companies, with a note;
- `sales_find` — find companies and people by name, domain or LinkedIn;
- `sales_dossier` — one company or person with the whole timeline;
- `sales_import` — companies and people from Apollo (or anywhere) as JSON;
- `sales_log_touch` — log a touch a person describes ("I commented on X's post");
- `sales_update_person` — edit a person, or record that they left;
- `sales_progress` — how the outreach moves, week by week, and this week's pace;
- `sales_pipeline` — the Pipedrive report;
- `sales_push_to_pipedrive` — the hand-over, under the same rule as the button.

A typical daily prompt: *"Process today's sales research batch."* The agent
calls `sales_research_batch`, searches the web for each company and its key
people within the rules, records what it finds with `sales_add_signals` and
closes each company with `sales_mark_researched`.
