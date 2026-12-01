import { describe, expect, it } from "vitest";

import {
  batchProgress,
  byAttention,
  mapCompanies,
  companySortValue,
  filterCompanies,
  filterPeople,
  filterSignals,
  lastLeft,
  passedToday,
  personSortValue,
  searchSales,
  sortRows,
  timeline,
} from "./tables";
import type { Company, Person, Signal, Touch } from "./types";

const TODAY = "2026-12-01";

function company(over: Partial<Company> & { id: string; name: string }): Company {
  return {
    segment: "dream100",
    stage: "research",
    people_count: 0,
    engaged_count: 0,
    quiet_days: null,
    signals_30d: 0,
    due: false,
    can_push: false,
    attention: [],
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
    next_step: "",
    guest_invited: false,
    attention: [],
    ...over,
  };
}

const acme = company({ id: "c1", name: "Acme Cloud", domain: "acme.io", segment: "dream100", stage: "warming", due: true, quiet_days: 20, owner: "tym83" });
const beta = company({ id: "c2", name: "Beta Systems", domain: "beta.de", segment: "integrator", stage: "connected", quiet_days: 3, owner: "kvaps" });
const cncf = company({ id: "c3", name: "CNCF", segment: "foundation", stage: "research", quiet_days: null });
const companies = [acme, beta, cncf];
const byId = new Map(companies.map((c) => [c.id, c]));

describe("filterCompanies", () => {
  it("keeps everything with no filter set", () => {
    expect(filterCompanies(companies, {}, 14)).toHaveLength(3);
  });

  it("filters by segment, stage and owner exactly", () => {
    expect(filterCompanies(companies, { segment: "integrator" }, 14).map((c) => c.id)).toEqual(["c2"]);
    expect(filterCompanies(companies, { stage: "research" }, 14).map((c) => c.id)).toEqual(["c3"]);
    expect(filterCompanies(companies, { owner: "tym83" }, 14).map((c) => c.id)).toEqual(["c1"]);
  });

  it("'due today' keeps the companies the server marked due", () => {
    expect(filterCompanies(companies, { due: "1" }, 14).map((c) => c.id)).toEqual(["c1"]);
  });

  it("'quiet' keeps quiet days at or above the stale threshold, never an untouched company", () => {
    expect(filterCompanies(companies, { quiet: "1" }, 20).map((c) => c.id)).toEqual(["c1"]);
    expect(filterCompanies(companies, { quiet: "1" }, 21)).toEqual([]);
  });

  it("matches the text against name and domain, ignoring case", () => {
    expect(filterCompanies(companies, { q: "BETA.DE" }, 14).map((c) => c.id)).toEqual(["c2"]);
    expect(filterCompanies(companies, { q: "cloud" }, 14).map((c) => c.id)).toEqual(["c1"]);
  });
});

describe("sortRows", () => {
  it("sorts numbers and strings both ways", () => {
    expect(sortRows(companies, (c) => c.name, "desc").map((c) => c.id)).toEqual(["c3", "c2", "c1"]);
    expect(sortRows(companies, (c) => companySortValue(c, "quiet"), "asc").map((c) => c.id)).toEqual(["c2", "c1", "c3"]);
  });

  it("keeps rows without a value last in either direction", () => {
    expect(sortRows(companies, (c) => companySortValue(c, "quiet"), "desc").map((c) => c.id)).toEqual(["c1", "c2", "c3"]);
  });

  it("is stable for equal values", () => {
    const rows = [acme, beta, cncf];
    expect(sortRows(rows, () => 1, "asc").map((c) => c.id)).toEqual(["c1", "c2", "c3"]);
  });

  it("orders stages by the funnel, not alphabetically", () => {
    expect(sortRows(companies, (c) => companySortValue(c, "stage"), "asc").map((c) => c.stage)).toEqual([
      "research",
      "warming",
      "connected",
    ]);
  });
});

const anna = person({ id: "p1", name: "Anna Berg", title: "CTO", company_id: "c1", role: "decision_maker", stage: "ready", ready_to_connect: true, quiet_days: 2, our_touches: 3, their_reactions: 1 });
const bob = person({ id: "p2", name: "Bob Ito", title: "SRE lead", company_id: "c2", role: "technical", stage: "connected", quiet: true, quiet_days: 30, offer_reasons: ["Talk at KubeCon"] });
const cleo = person({ id: "p3", name: "Cleo Park", title: "VP Eng", employer: "Gamma", alumni: true, stage: "warming", history: [{ company_id: "c1", company_name: "Acme Cloud", title: "Director", until: "2026-10-01" }, { company_name: "Older Co", until: "2024-01-01" }] });
const dan = person({ id: "p4", name: "Dan Cold", company_id: "c3", stage: "cold" });
const people = [anna, bob, cleo, dan];

describe("filterPeople", () => {
  it("leaves alumni out unless asked for", () => {
    expect(filterPeople(people, byId, {}).map((p) => p.id)).toEqual(["p1", "p2", "p4"]);
    expect(filterPeople(people, byId, { alumni: "1" }).map((p) => p.id)).toEqual(["p1", "p2", "p3", "p4"]);
  });

  it("filters by stage, role and the company's segment", () => {
    expect(filterPeople(people, byId, { stage: "connected" }).map((p) => p.id)).toEqual(["p2"]);
    expect(filterPeople(people, byId, { role: "technical" }).map((p) => p.id)).toEqual(["p2"]);
    expect(filterPeople(people, byId, { segment: "foundation" }).map((p) => p.id)).toEqual(["p4"]);
  });

  it("filters by the server's flags: gone quiet, ready to connect, has reasons", () => {
    expect(filterPeople(people, byId, { quiet: "1" }).map((p) => p.id)).toEqual(["p2"]);
    expect(filterPeople(people, byId, { ready: "1" }).map((p) => p.id)).toEqual(["p1"]);
    expect(filterPeople(people, byId, { reasons: "1" }).map((p) => p.id)).toEqual(["p2"]);
  });

  it("matches the text against name, title and company", () => {
    expect(filterPeople(people, byId, { q: "acme" }).map((p) => p.id)).toEqual(["p1"]);
    expect(filterPeople(people, byId, { q: "sre" }).map((p) => p.id)).toEqual(["p2"]);
    expect(filterPeople(people, byId, { q: "gamma", alumni: "1" }).map((p) => p.id)).toEqual(["p3"]);
  });

  it("sorts by company name through the company it works at", () => {
    const sorted = sortRows(filterPeople(people, byId, {}), (p) => personSortValue(p, "company", byId), "asc");
    expect(sorted.map((p) => p.id)).toEqual(["p1", "p2", "p4"]);
  });
});

describe("lastLeft", () => {
  it("is the company they left most recently, by the latest 'until', wherever it sits in the history", () => {
    expect(lastLeft(cleo)?.company_name).toBe("Acme Cloud");
  });

  it("is the history's last entry when no entry is dated", () => {
    const p = person({ id: "x", name: "x", history: [{ company_name: "First" }, { company_name: "Second" }] });
    expect(lastLeft(p)?.company_name).toBe("Second");
  });

  it("is nothing for a person who never moved", () => {
    expect(lastLeft(anna)).toBeUndefined();
  });
});

function signal(over: Partial<Signal> & { id: string; at: string }): Signal {
  return { company_id: "c1", category: "news", title: over.id, ...over };
}

const signals = [
  signal({ id: "s1", at: "2026-11-30", category: "appearance", relevance: 3, format: "talk" }),
  signal({ id: "s2", at: "2026-10-15", category: "funding", relevance: 2, company_id: "c2" }),
  signal({ id: "s3", at: "2026-11-25", category: "news", relevance: 1 }),
  signal({ id: "s4", at: "2026-06-01", category: "hiring" }),
];

describe("filterSignals", () => {
  it("lists newest first", () => {
    expect(filterSignals(signals, {}, TODAY).map((s) => s.id)).toEqual(["s1", "s3", "s2", "s4"]);
  });

  it("keeps the period's days, today included, and everything for 'all'", () => {
    expect(filterSignals(signals, { period: "7" }, TODAY).map((s) => s.id)).toEqual(["s1", "s3"]);
    expect(filterSignals(signals, { period: "90" }, TODAY).map((s) => s.id)).toEqual(["s1", "s3", "s2"]);
    expect(filterSignals(signals, { period: "" }, TODAY)).toHaveLength(4);
  });

  it("counts a signal exactly at the period's edge as inside it", () => {
    expect(filterSignals([signal({ id: "edge", at: "2026-11-24" })], { period: "7" }, TODAY)).toHaveLength(1);
    expect(filterSignals([signal({ id: "out", at: "2026-11-23" })], { period: "7" }, TODAY)).toHaveLength(0);
  });

  it("filters by category, company, appearances only and minimum relevance", () => {
    expect(filterSignals(signals, { category: "funding" }, TODAY).map((s) => s.id)).toEqual(["s2"]);
    expect(filterSignals(signals, { company: "c2" }, TODAY).map((s) => s.id)).toEqual(["s2"]);
    expect(filterSignals(signals, { appearances: "1" }, TODAY).map((s) => s.id)).toEqual(["s1"]);
    expect(filterSignals(signals, { min: "2" }, TODAY).map((s) => s.id)).toEqual(["s1", "s2"]);
  });

  it("treats a signal with no relevance as low", () => {
    expect(filterSignals(signals, { min: "1" }, TODAY).map((s) => s.id)).toContain("s4");
    expect(filterSignals(signals, { min: "2" }, TODAY).map((s) => s.id)).not.toContain("s4");
  });
});

describe("timeline", () => {
  const touches: Touch[] = [
    { id: "t1", at: "2026-11-29", kind: "comment_post", person_id: "p1" },
    { id: "t2", at: "2026-11-30", kind: "reacted", person_id: "p1" },
  ];
  const sigs = [signal({ id: "s9", at: "2026-11-30" }), signal({ id: "s8", at: "2026-11-01" })];

  it("merges touches and signals, newest first", () => {
    expect(timeline(touches, sigs, "all").map((i) => i.item.id)).toEqual(["t2", "s9", "t1", "s8"]);
  });

  it("shows one side when filtered", () => {
    expect(timeline(touches, sigs, "touches").map((i) => i.item.id)).toEqual(["t2", "t1"]);
    expect(timeline(touches, sigs, "signals").map((i) => i.item.id)).toEqual(["s9", "s8"]);
  });
});

describe("batch progress", () => {
  it("counts a company as passed when either pass is dated today", () => {
    expect(passedToday(company({ id: "x", name: "x", researched_at: TODAY }), TODAY)).toBe(true);
    expect(passedToday(company({ id: "x", name: "x", people_checked_at: TODAY }), TODAY)).toBe(true);
    expect(passedToday(company({ id: "x", name: "x", researched_at: "2026-11-30" }), TODAY)).toBe(false);
  });

  it("reads a timestamp's day", () => {
    expect(passedToday(company({ id: "x", name: "x", researched_at: `${TODAY}T08:00:00Z` }), TODAY)).toBe(true);
  });

  it("counts passed companies out of the batch, ignoring ids it does not know", () => {
    const m = new Map<string, Company>([
      ["a", company({ id: "a", name: "a", researched_at: TODAY })],
      ["b", company({ id: "b", name: "b" })],
    ]);
    expect(batchProgress(["a", "b", "gone"], m, TODAY)).toEqual({ passed: 1, total: 2 });
  });
});

describe("searchSales", () => {
  const state = { companies, people };

  it("finds companies by name or domain and people by name or title", () => {
    expect(searchSales(state, "acme").map((r) => r.id)).toEqual(["c1", "p1"]);
    expect(searchSales(state, "beta.de").map((r) => r.id)).toEqual(["c2"]);
    expect(searchSales(state, "vp eng").map((r) => r.id)).toEqual(["p3"]);
  });

  it("ranks a name that starts with the text above one that merely contains it", () => {
    const res = searchSales(state, "b");
    expect(res[0].name).toBe("Beta Systems");
  });

  it("returns nothing for blank text and stops at the limit", () => {
    expect(searchSales(state, "  ")).toEqual([]);
    expect(searchSales(state, "a", 2)).toHaveLength(2);
  });
});

describe("the attention filter", () => {
  const a = company({ id: "a", name: "A", attention: ["news", "quiet"] });
  const b = company({ id: "b", name: "B" });
  it("keeps any code with 'any', one code by name, everything when unset", () => {
    expect(filterCompanies([a, b], { attn: "any" }, 14).map((c) => c.id)).toEqual(["a"]);
    expect(filterCompanies([a, b], { attn: "quiet" }, 14).map((c) => c.id)).toEqual(["a"]);
    expect(filterCompanies([a, b], { attn: "push" }, 14)).toEqual([]);
    expect(filterCompanies([a, b], {}, 14)).toHaveLength(2);
  });

  it("filters people the same way", () => {
    const p = person({ id: "x", name: "X", attention: ["invite_guest"] });
    const q = person({ id: "y", name: "Y" });
    expect(filterPeople([p, q], byId, { attn: "invite_guest" }).map((r) => r.id)).toEqual(["x"]);
  });
});

describe("mapCompanies", () => {
  const list = [
    company({ id: "quiet", name: "Q", stage: "conversation", attention: ["quiet"] }),
    company({ id: "plain-late", name: "Late", stage: "commercial" }),
    company({ id: "plain-early", name: "Early", stage: "research" }),
    company({ id: "push", name: "P", stage: "commercial", attention: ["push"] }),
    company({ id: "parked", name: "Parked", stage: "parked", parked: true, attention: ["push"] }),
    company({ id: "int", name: "Integrator", segment: "integrator", attention: ["news"] }),
  ];

  it("puts attention first by urgency, then the more mature stage, then the name; never a parked one", () => {
    expect(mapCompanies(list, "dream100", false).map((c) => c.id)).toEqual(["push", "quiet", "plain-late", "plain-early"]);
  });

  it("takes every segment with 'all' and only attention when asked", () => {
    expect(mapCompanies(list, "all", true).map((c) => c.id)).toEqual(["push", "int", "quiet"]);
  });

  it("orders people by attention, then stage", () => {
    const people = [
      person({ id: "cold", name: "C" }),
      person({ id: "conn", name: "B", stage: "connected" }),
      person({ id: "w", name: "A", attention: ["write"] }),
    ];
    expect(byAttention(people).map((p) => p.id)).toEqual(["w", "conn", "cold"]);
  });
});
