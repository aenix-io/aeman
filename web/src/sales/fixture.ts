// A small, consistent sales state and Pipedrive report for the screen tests:
// what the server would answer for three companies on 2026-12-01.

import { vi } from "vitest";

import { indexState, type SalesCtx } from "./context";
import type { Route } from "./routes";
import type { Company, Person, PipelineReport, SalesState } from "./types";

export const TODAY = "2026-12-01";

function company(over: Partial<Company> & { id: string; name: string }): Company {
  return {
    segment: "dream100",
    stage: "research",
    people_count: 0,
    engaged_count: 0,
    quiet_days: null,
    signals_30d: 0,
    due: true,
    can_push: false,
    ...over,
  };
}

function person(over: Partial<Person> & { id: string; name: string }): Person {
  return {
    stage: "cold",
    our_touches: 0,
    their_reactions: 0,
    quiet_days: null,
    quiet: false,
    ready_to_connect: false,
    offer_reasons: [],
    next_step: "Comment on a post",
    ...over,
  };
}

export function salesState(over: Partial<SalesState> = {}): SalesState {
  return {
    settings: {
      stale_days: 14,
      connect_after_touches: 3,
      connect_after_reactions: 1,
      batch_size: 0,
      research_cycle_days: 7,
      offer_window_days: 14,
      event_lookahead_days: 30,
      research_rules: "Company news, hiring, talks.",
      currency: "EUR",
      fx: { USD: 0.92 },
      pipedrive: { deal_title_suffix: "Cozystack" },
    },
    companies: [
      company({
        id: "c1",
        name: "Acme Cloud",
        domain: "acme.io",
        stage: "warming",
        researched_at: TODAY,
        research_note: "Raised a Series B; hiring platform engineers.",
        people_count: 2,
        engaged_count: 1,
        quiet_days: 2,
        last_touch: { at: "2026-11-29", by: "tym83", kind: "comment_post", person_id: "p1" },
        push_blocker: "Nobody at Acme Cloud has answered commercially yet.",
      }),
      company({ id: "c2", name: "Beta Systems", segment: "integrator", stage: "connected", people_checked_at: TODAY, people_count: 1, engaged_count: 1, quiet_days: 20 }),
      company({ id: "c3", name: "Gamma Hosting", stage: "research", researched_at: "2026-11-20" }),
    ],
    people: [
      person({
        id: "p1",
        name: "Anna Berg",
        title: "CTO",
        company_id: "c1",
        stage: "ready",
        our_touches: 3,
        their_reactions: 1,
        quiet_days: 2,
        ready_to_connect: true,
        next_step: "Send a connection request",
        linkedin: "https://www.linkedin.com/in/anna",
        last_touch: { at: "2026-11-29", by: "tym83", kind: "comment_post" },
      }),
      person({ id: "p2", name: "Arno Diaz", title: "SRE", company_id: "c1" }),
      person({
        id: "p3",
        name: "Bob Ito",
        title: "VP Engineering",
        company_id: "c2",
        stage: "connected",
        quiet: true,
        quiet_days: 20,
        offer_reasons: ["Talk at KubeCon: “Running VMs on Kubernetes”"],
        next_step: "Write with a reason",
        last_touch: { at: "2026-11-11", by: "kvaps", kind: "connect_accepted" },
      }),
    ],
    touches: [{ id: "t1", at: "2026-11-29", kind: "comment_post", person_id: "p1", company_id: "c1", by: "tym83" }],
    signals: [],
    events: [],
    today: {
      date: TODAY,
      batch_size: 3,
      batch: ["c1", "c2", "c3"],
      due_total: 3,
      ready: ["p1"],
      offers: [{ person_id: "p3", reasons: ["Talk at KubeCon: “Running VMs on Kubernetes”"] }],
      quiet: ["p3"],
    },
    me: "tym83",
    can_write: true,
    pipedrive: { configured: true, url: "https://acme.pipedrive.com" },
    ...over,
  };
}

export function salesCtx(state: SalesState = salesState(), route: Route = { view: "today", query: {} }): SalesCtx {
  return {
    state,
    today: state.today.date,
    ...indexState(state),
    canWrite: state.can_write,
    route,
    navigate: vi.fn(),
    setQuery: vi.fn(),
    run: vi.fn(async () => ({ ok: false as const })),
    toast: vi.fn(),
  };
}

export function pipelineReport(over: Partial<PipelineReport> = {}): PipelineReport {
  return {
    generated_at: "2026-12-01T09:00:00Z",
    currency: "EUR",
    totals: {
      open_value: 1_234_567,
      open_count: 18,
      weighted_value: 410_000,
      open_value_30d_ago: 1_028_806,
      new_30d_value: 340_000,
      new_30d_count: 5,
      new_prev_30d_value: 400_000,
      new_prev_30d_count: 6,
      won_30d_value: 120_000,
      won_30d_count: 2,
      lost_30d_value: 45_000,
      lost_30d_count: 1,
      win_rate_90d: 0.4166,
      avg_days_to_win: 47.6,
      overdue_count: 3,
      overdue_value: 90_000,
    },
    pipelines: [
      {
        id: 1,
        name: "Platform deals",
        open_value: 1_234_567,
        open_count: 18,
        stages: [
          { id: 11, name: "Qualified", probability: 10, count: 9, value: 400_000, weighted: 40_000 },
          { id: 12, name: "Proposal sent", probability: 50, count: 6, value: 634_567, weighted: 317_283 },
          { id: 13, name: "Negotiation", probability: 80, count: 3, value: 200_000, weighted: 160_000 },
        ],
      },
    ],
    weekly_new: Array.from({ length: 12 }, (_, i) => ({
      week_start: `2026-${i < 4 ? "09" : i < 8 ? "10" : "11"}-0${(i % 4) + 1}`,
      count: i % 3,
      value: (i % 3) * 40_000,
    })),
    monthly: ["2026-07", "2026-08", "2026-09", "2026-10", "2026-11", "2026-12"].map((month, i) => ({
      month,
      won_value: i * 20_000,
      won_count: i,
      lost_value: (5 - i) * 10_000,
      lost_count: 5 - i,
    })),
    forecast: [
      { bucket: "overdue", count: 3, value: 90_000, weighted: 40_000 },
      { bucket: "2026-12", count: 4, value: 300_000, weighted: 150_000 },
      { bucket: "2027-01", count: 2, value: 200_000, weighted: 60_000 },
      { bucket: "later", count: 5, value: 500_000, weighted: 100_000 },
      { bucket: "undated", count: 4, value: 144_567, weighted: 60_000 },
    ],
    moved: [{ id: 501, title: "Delta — Cozystack", org: "Delta", stage: "Proposal sent", status: "open", value: 80_000, at: "2026-11-28" }],
    lost_recent: [
      { id: 502, title: "Epsilon — Cozystack", org: "Epsilon", stage: "Qualified", status: "lost", value: 45_000, at: "2026-11-20", lost_reason: "Chose a hyperscaler" },
    ],
    overdue: [],
    from_sales: [
      { id: 503, title: "Acme Cloud — Cozystack", org: "Acme Cloud", stage: "Qualified", status: "open", value: 60_000, at: "2026-11-30", company_id: "c1" },
    ],
    unknown_currencies: ["GBP"],
    ...over,
  };
}
