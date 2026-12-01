// Signals: the market signals and public appearances, newest first; and our
// own events, whose upcoming dates give connected people a reason to hear
// from us.

import { useMemo, useState } from "react";

import { salesApi } from "../api";
import { Chip, ConfirmButton, Empty, ExternalLink, RelDate, Segmented } from "../components";
import { Link, useSales } from "../context";
import { absoluteDate } from "../format";
import { EventForm, SignalForm } from "../forms";
import { SIGNAL_CATEGORIES, categoryLabel } from "../kinds";
import { companyHref, personHref } from "../routes";
import { filterSignals } from "../tables";
import { Relevance } from "../Timeline";
import type { SalesEvent, Signal } from "../types";
import { Toggle } from "./Companies";

type PeriodValue = "7" | "30" | "90" | "all";

export function SignalsScreen() {
  const { state, companies, people, route, setQuery, canWrite, run, today } = useSales();
  const q = route.query;
  const [editing, setEditing] = useState<null | "new" | Signal>(null);
  const [event, setEvent] = useState<null | "new" | SalesEvent>(null);
  const period = (["7", "30", "90"].includes(q.period) ? q.period : "all") as PeriodValue;
  const rows = filterSignals(state.signals, { ...q, period: period === "all" ? "" : period }, today);
  const companyList = useMemo(() => [...state.companies].sort((a, b) => a.name.localeCompare(b.name)), [state.companies]);
  const events = useMemo(() => [...state.events].sort((a, b) => b.date.localeCompare(a.date)), [state.events]);

  return (
    <div className="sales-page">
      <div className="sales-filters">
        <Segmented<PeriodValue>
          label="Period"
          value={period}
          onChange={(v) => setQuery({ period: v === "all" ? "" : v })}
          options={[
            { value: "7", label: "7 d" },
            { value: "30", label: "30 d" },
            { value: "90", label: "90 d" },
            { value: "all", label: "All" },
          ]}
        />
        <select aria-label="Category" value={q.category ?? ""} onChange={(e) => setQuery({ category: e.target.value })}>
          <option value="">All categories</option>
          {SIGNAL_CATEGORIES.map((c) => (
            <option key={c} value={c}>
              {categoryLabel(c)}
            </option>
          ))}
        </select>
        <select aria-label="Company" value={q.company ?? ""} onChange={(e) => setQuery({ company: e.target.value })}>
          <option value="">All companies</option>
          {companyList.map((c) => (
            <option key={c.id} value={c.id}>
              {c.name}
            </option>
          ))}
        </select>
        <select aria-label="Minimum relevance" value={q.min ?? ""} onChange={(e) => setQuery({ min: e.target.value })}>
          <option value="">Any relevance</option>
          <option value="2">Relevance 2+</option>
          <option value="3">Relevance 3</option>
        </select>
        <Toggle label="Appearances only" on={q.appearances === "1"} onChange={(on) => setQuery({ appearances: on ? "1" : "" })} />
        <span className="sales-filters-end">
          <Chip>{rows.length} signals</Chip>
          {canWrite && state.companies.length > 0 && (
            <button type="button" className="btn btn-primary" onClick={() => setEditing("new")}>
              Add signal
            </button>
          )}
        </span>
      </div>

      {rows.length === 0 ? (
        <Empty>{state.signals.length === 0 ? "No signals recorded yet." : "No signals match these filters."}</Empty>
      ) : (
        <ol className="sales-feed">
          {rows.map((s) => {
            const co = companies.get(s.company_id);
            const p = s.person_id ? people.get(s.person_id) : undefined;
            return (
              <li key={s.id} className="sales-feed-item">
                <div className="sales-feed-meta">
                  <RelDate at={s.at} />
                  {co && <Link href={companyHref(co.id)} className="sales-strong">{co.name}</Link>}
                  {p ? <Link href={personHref(p.id)}>{p.name}</Link> : s.person_name && <span>{s.person_name}</span>}
                  <Chip>{categoryLabel(s.category)}</Chip>
                  {s.category === "appearance" && (s.format || s.venue) && (
                    <span className="sales-muted">{[s.format, s.venue].filter(Boolean).join(" · ")}</span>
                  )}
                  <Relevance value={s.relevance} />
                  <span className="sales-muted">{s.source === "agent" ? "agent" : (s.by ?? "manual")}</span>
                  {canWrite && (
                    <span className="sales-feed-actions">
                      <button type="button" className="sales-icon-btn" onClick={() => setEditing(s)} title="Edit signal" aria-label="Edit signal">
                        ✎
                      </button>
                      <ConfirmButton label="×" title="Delete signal" onConfirm={() => run(() => salesApi.deleteSignal(s.id))} />
                    </span>
                  )}
                </div>
                <div className="sales-feed-title">{s.url ? <ExternalLink href={s.url}>{s.title}</ExternalLink> : s.title}</div>
                {s.summary && <p className="sales-feed-summary">{s.summary}</p>}
              </li>
            );
          })}
        </ol>
      )}

      <section className="sales-section" aria-label="Our events">
        <div className="sales-section-head">
          <h2 className="sales-h2">Our events</h2>
          {canWrite && (
            <button type="button" className="btn" onClick={() => setEvent("new")}>
              Add event
            </button>
          )}
        </div>
        {events.length === 0 ? (
          <Empty>No events of ours on record.</Empty>
        ) : (
          <ul className="sales-events">
            {events.map((e) => {
              const upcoming = (e.end_date ?? e.date) >= today;
              return (
                <li key={e.id} className={upcoming ? "sales-event-upcoming" : "sales-event-past"}>
                  <span className="sales-event-date" title={absoluteDate(e.date)}>
                    {e.date}
                    {e.end_date && e.end_date !== e.date ? ` – ${e.end_date}` : ""}
                  </span>
                  <span className="sales-strong">{e.url ? <ExternalLink href={e.url}>{e.name}</ExternalLink> : e.name}</span>
                  {e.location && <span className="sales-muted">{e.location}</span>}
                  {upcoming ? <Chip>Upcoming · <RelDate at={e.date} /></Chip> : <span className="sales-muted">Past</span>}
                  {e.topics && e.topics.length > 0 && <span className="sales-muted">{e.topics.join(", ")}</span>}
                  {canWrite && (
                    <span className="sales-feed-actions">
                      <button type="button" className="sales-icon-btn" onClick={() => setEvent(e)} title="Edit event" aria-label="Edit event">
                        ✎
                      </button>
                      <ConfirmButton label="×" title="Delete event" onConfirm={() => run(() => salesApi.deleteEvent(e.id))} />
                    </span>
                  )}
                </li>
              );
            })}
          </ul>
        )}
      </section>

      {editing && <SignalForm signal={editing === "new" ? undefined : editing} companyId={q.company} onClose={() => setEditing(null)} />}
      {event && <EventForm event={event === "new" ? undefined : event} onClose={() => setEvent(null)} />}
    </div>
  );
}
