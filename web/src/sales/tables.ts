// What the sales tables and lists show: filters over the server's rows (the
// query string carries them), sorting, the merged timeline, the search box,
// today's batch progress. Pure; every stage, count and flag it reads is the
// server's derivation — nothing here re-derives one.

import { dayDiff } from "./format";
import { COMPANY_STAGES, PERSON_STAGES } from "./kinds";
import type { Company, Employment, Person, Signal, Touch } from "./types";

export type Dir = "asc" | "desc";
export type SortValue = string | number | null | undefined;

const on = (flag: string | undefined) => flag === "1";
const day = (iso: string | undefined) => (iso ?? "").slice(0, 10);

function has(text: string | undefined, needle: string): boolean {
  return (text ?? "").toLowerCase().includes(needle);
}

/** sortRows: a stable sort by one value; rows without a value stay last either way. */
export function sortRows<T>(rows: readonly T[], value: (row: T) => SortValue, dir: Dir): T[] {
  const sign = dir === "asc" ? 1 : -1;
  return rows
    .map((row, i) => ({ row, i, v: value(row) }))
    .sort((a, b) => {
      const an = a.v === null || a.v === undefined || a.v === "";
      const bn = b.v === null || b.v === undefined || b.v === "";
      if (an || bn) {
        return an === bn ? a.i - b.i : an ? 1 : -1;
      }
      let c: number;
      if (typeof a.v === "number" && typeof b.v === "number") {
        c = a.v - b.v;
      } else {
        c = String(a.v).localeCompare(String(b.v), undefined, { sensitivity: "base", numeric: true });
      }
      return c === 0 ? a.i - b.i : c * sign;
    })
    .map((x) => x.row);
}

// ---- companies ----

export interface CompanyFilters {
  segment?: string;
  stage?: string;
  due?: string;
  quiet?: string;
  owner?: string;
  q?: string;
}

export function filterCompanies(companies: readonly Company[], f: CompanyFilters, staleDays: number): Company[] {
  const q = (f.q ?? "").trim().toLowerCase();
  return companies.filter(
    (c) =>
      (!f.segment || c.segment === f.segment) &&
      (!f.stage || c.stage === f.stage) &&
      (!on(f.due) || c.due) &&
      (!on(f.quiet) || (c.quiet_days !== null && c.quiet_days >= staleDays)) &&
      (!f.owner || c.owner === f.owner) &&
      (!q || has(c.name, q) || has(c.domain, q)),
  );
}

export type CompanySortKey =
  | "name"
  | "segment"
  | "stage"
  | "people"
  | "last"
  | "quiet"
  | "signal"
  | "research"
  | "people_pass";

export function companySortValue(c: Company, key: string): SortValue {
  switch (key) {
    case "segment":
      return c.segment;
    case "stage":
      return COMPANY_STAGES.indexOf(c.stage);
    case "people":
      return c.engaged_count;
    case "last":
      return c.last_touch?.at;
    case "quiet":
      return c.quiet_days;
    case "signal":
      return c.last_signal?.at;
    case "research":
      return c.researched_at;
    case "people_pass":
      return c.people_checked_at;
    default:
      return c.name;
  }
}

// ---- people ----

export interface PeopleFilters {
  stage?: string;
  segment?: string;
  role?: string;
  quiet?: string;
  ready?: string;
  reasons?: string;
  alumni?: string;
  q?: string;
}

export function companyName(p: Person, companies: ReadonlyMap<string, Company>): string {
  return (p.company_id && companies.get(p.company_id)?.name) || p.employer || "";
}

export function filterPeople(
  people: readonly Person[],
  companies: ReadonlyMap<string, Company>,
  f: PeopleFilters,
): Person[] {
  const q = (f.q ?? "").trim().toLowerCase();
  return people.filter((p) => {
    const c = p.company_id ? companies.get(p.company_id) : undefined;
    return (
      (on(f.alumni) || !p.alumni) &&
      (!f.stage || p.stage === f.stage) &&
      (!f.segment || c?.segment === f.segment) &&
      (!f.role || p.role === f.role) &&
      (!on(f.quiet) || p.quiet) &&
      (!on(f.ready) || p.ready_to_connect) &&
      (!on(f.reasons) || p.offer_reasons.length > 0) &&
      (!q || has(p.name, q) || has(p.title, q) || has(companyName(p, companies), q))
    );
  });
}

export function personSortValue(p: Person, key: string, companies: ReadonlyMap<string, Company>): SortValue {
  switch (key) {
    case "company":
      return companyName(p, companies);
    case "title":
      return p.title;
    case "role":
      return p.role;
    case "stage":
      return PERSON_STAGES.indexOf(p.stage);
    case "touches":
      return p.our_touches * 1000 + p.their_reactions;
    case "last":
      return p.last_touch?.at;
    case "quiet":
      return p.quiet_days;
    case "next":
      return p.next_step;
    case "left":
      return lastLeft(p)?.until;
    default:
      return p.name;
  }
}

/** lastLeft: the company an alumnus left most recently — the entry with the
 *  latest `until`; among undated ones (or ties) the later in the history. */
export function lastLeft(p: Person): Employment | undefined {
  let best: Employment | undefined;
  for (const e of p.history ?? []) {
    if (!best || (e.until ?? "") >= (best.until ?? "")) {
      best = e;
    }
  }
  return best;
}

// ---- signals ----

export interface SignalFilters {
  category?: string;
  company?: string;
  appearances?: string;
  min?: string;
  period?: string;
}

function newestFirst<T extends { at: string; created_at?: string }>(rows: readonly T[]): T[] {
  return rows
    .map((row, i) => ({ row, i }))
    .sort((a, b) => {
      const c = day(b.row.at).localeCompare(day(a.row.at));
      if (c !== 0) {
        return c;
      }
      const t = (b.row.created_at ?? "").localeCompare(a.row.created_at ?? "");
      return t !== 0 ? t : a.i - b.i;
    })
    .map((x) => x.row);
}

export function filterSignals(signals: readonly Signal[], f: SignalFilters, today: string): Signal[] {
  const min = Number(f.min) || 0;
  const period = Number(f.period) || 0;
  return newestFirst(
    signals.filter(
      (s) =>
        (!f.category || s.category === f.category) &&
        (!f.company || s.company_id === f.company) &&
        (!on(f.appearances) || s.category === "appearance") &&
        (s.relevance ?? 1) >= min &&
        (!period || dayDiff(s.at, today) <= period),
    ),
  );
}

// ---- timeline ----

export type TimelineFilter = "all" | "touches" | "signals";
export type TimelineItem =
  | { type: "touch"; at: string; item: Touch }
  | { type: "signal"; at: string; item: Signal };

/** timeline: touches and signals merged, newest first (a touch before a signal of the same day). */
export function timeline(touches: readonly Touch[], signals: readonly Signal[], filter: TimelineFilter): TimelineItem[] {
  const items: TimelineItem[] = [];
  if (filter !== "signals") {
    for (const t of touches) {
      items.push({ type: "touch", at: t.at, item: t });
    }
  }
  if (filter !== "touches") {
    for (const s of signals) {
      items.push({ type: "signal", at: s.at, item: s });
    }
  }
  return items
    .map((x, i) => ({ x, i }))
    .sort((a, b) => day(b.x.at).localeCompare(day(a.x.at)) || a.i - b.i)
    .map((y) => y.x);
}

// ---- today ----

export function passedToday(c: Company, today: string): boolean {
  return day(c.researched_at) === today || day(c.people_checked_at) === today;
}

export function batchProgress(
  batch: readonly string[],
  companies: ReadonlyMap<string, Company>,
  today: string,
): { passed: number; total: number } {
  let passed = 0;
  let total = 0;
  for (const id of batch) {
    const c = companies.get(id);
    if (!c) {
      continue;
    }
    total++;
    if (passedToday(c, today)) {
      passed++;
    }
  }
  return { passed, total };
}

export function isToday(iso: string | undefined, today: string): boolean {
  return day(iso) === today;
}

// ---- search ----

export interface SearchResult {
  type: "company" | "person";
  id: string;
  name: string;
  detail: string;
}

function rank(fields: (string | undefined)[], q: string): number {
  let best = Infinity;
  fields.forEach((f, fi) => {
    const s = (f ?? "").toLowerCase();
    const i = s.indexOf(q);
    if (i < 0) {
      return;
    }
    // A name that starts with the text, then a word that does, then anything
    // else; a later field (title, company) counts below the name.
    const r = (i === 0 ? 0 : /\s|[-.@/]/.test(s[i - 1]) ? 1 : 2) + fi * 3;
    best = Math.min(best, r);
  });
  return best;
}

export function searchSales(
  state: { companies: readonly Company[]; people: readonly Person[] },
  text: string,
  limit = 12,
): SearchResult[] {
  const q = text.trim().toLowerCase();
  if (!q) {
    return [];
  }
  const byId = new Map(state.companies.map((c) => [c.id, c]));
  const hits: { r: number; order: number; res: SearchResult }[] = [];
  let order = 0;
  for (const c of state.companies) {
    const r = rank([c.name, c.domain], q);
    if (r < Infinity) {
      hits.push({ r, order: order++, res: { type: "company", id: c.id, name: c.name, detail: c.domain ?? "" } });
    }
  }
  for (const p of state.people) {
    const co = companyName(p, byId);
    const r = rank([p.name, p.title, co], q);
    if (r < Infinity) {
      const detail = [p.title, co].filter(Boolean).join(" · ");
      hits.push({ r, order: order++, res: { type: "person", id: p.id, name: p.name, detail } });
    }
  }
  return hits
    .sort((a, b) => a.r - b.r || a.order - b.order)
    .slice(0, limit)
    .map((h) => h.res);
}
