// Progress: how the outreach moves. The funnel of companies as it stands,
// this week's pace against the weekly targets, the people by stage week by
// week, what was done each week, and who moved up. Every number is the
// server's (GET /api/sales/progress); this screen draws them.

import { useCallback, useEffect, useState } from "react";

import { salesApi } from "../api";
import { ColumnChart, StackedColumnChart } from "../charts";
import { Empty, StageChip } from "../components";
import { Link, useSales } from "../context";
import { absoluteDate } from "../format";
import { PERSON_STAGES, SEGMENTS, segmentLabel, stageLabel } from "../kinds";
import { personHref } from "../routes";
import type { Progress, ProgressActivity } from "../types";
import { Toggle } from "./Companies";

const WEEKS = 12;

function weekLabel(iso: string): string {
  const d = absoluteDate(iso).split(", ")[1] ?? iso;
  return d.split(" ").slice(0, 2).join(" ");
}

function pct(n: number, of: number): string {
  return of > 0 ? `${Math.round((n / of) * 100)}%` : "—";
}

function Funnel({ now }: { now: Progress["now"] }) {
  const total = now.companies;
  const rows: { key: string; label: string; value: number }[] = [
    { key: "companies", label: "Companies", value: now.companies },
    { key: "engaged", label: "Engaged", value: now.engaged },
    { key: "connected", label: "Connected", value: now.connected },
    { key: "conversation", label: "In conversation", value: now.conversation },
    { key: "commercial", label: "Commercial", value: now.commercial },
    { key: "pipedrive", label: "In Pipedrive", value: now.pipedrive },
  ];
  return (
    <section className="sales-funnel" aria-label="Companies now">
      <h2 className="sales-h3">Companies now</h2>
      <ol className="sales-funnel-rows">
        {rows.map((r) => (
          <li key={r.key} className="sales-funnel-row">
            <span className="sales-funnel-label">{r.label}</span>
            <span className="sales-funnel-track" aria-hidden="true">
              <span className="sales-funnel-bar" style={{ width: total > 0 ? `${Math.max(r.value > 0 ? 1 : 0, (r.value / total) * 100)}%` : 0 }} />
            </span>
            <span className="sales-funnel-num">
              <strong>{r.value}</strong> <span className="sales-muted">{pct(r.value, total)}</span>
            </span>
          </li>
        ))}
      </ol>
      <p className="sales-muted sales-funnel-foot">
        On research schedule <strong className="sales-fg">{now.on_schedule}</strong> of {now.companies} · {now.people} people, {now.guests}{" "}
        {now.guests === 1 ? "guest" : "guests"}
      </p>
    </section>
  );
}

const PACE_LABEL: Record<string, string> = {
  touches: "Touches",
  connections: "Connections",
  guest_invites: "Guest invitations",
  offers: "Offers",
  meetings: "Meetings",
};

function PaceTile({ p }: { p: Progress["pace"][number] }) {
  const scale = Math.max(p.target, p.done, 1);
  const ahead = p.done >= p.expected;
  const expectedText = Number.isInteger(p.expected) ? String(p.expected) : p.expected.toFixed(1);
  return (
    <div className="sales-tile sales-pace">
      <span className="sales-tile-label">{PACE_LABEL[p.metric] ?? p.metric}</span>
      <span className="sales-tile-value">
        {p.done}
        <span className="sales-pace-target"> / {p.target}</span>
      </span>
      <span
        className="sales-pace-track"
        role="img"
        aria-label={`${p.done} of ${p.target}, ${expectedText} expected by today`}
      >
        <span className={`sales-pace-bar ${ahead ? "sales-pace-ahead" : "sales-pace-behind"}`} style={{ width: `${(p.done / scale) * 100}%` }} />
        {p.target > 0 && <span className="sales-pace-goal" style={{ left: `${(p.target / scale) * 100}%` }} />}
        <span className="sales-pace-mark" style={{ left: `${(p.expected / scale) * 100}%` }} />
      </span>
      <span className="sales-tile-sub">
        {p.target === 0 ? (
          <span className="sales-muted">no target</span>
        ) : (
          <span className={ahead ? "sales-delta-good" : "sales-delta-bad"}>
            {ahead ? "▲ ahead" : "▼ behind"}
          </span>
        )}
        <span className="sales-muted" title="expected by today at an even pace">
          {" "}
          · {expectedText} due by now
        </span>
      </span>
    </div>
  );
}

const ACTIVITY: { key: keyof ProgressActivity; label: string }[] = [
  { key: "our_touches", label: "Our touches" },
  { key: "reactions", label: "Their reactions" },
  { key: "connected", label: "Connections" },
  { key: "guest_invites", label: "Guest invitations" },
  { key: "offers", label: "Offers" },
  { key: "meetings", label: "Meetings" },
];

const count = (v: number) => String(Math.round(v));

export function ProgressView({ progress }: { progress: Progress }) {
  const { people } = useSales();
  const [withCold, setWithCold] = useState(true);
  const weeks = progress.weeks;
  const categories = weeks.map((w) => weekLabel(w.week_start));
  const stages = PERSON_STAGES.filter((s) => withCold || s !== "cold");
  const movers = progress.movers;

  return (
    <>
      <div className="sales-progress-top">
        <Funnel now={progress.now} />
        <section className="sales-progress-pace" aria-label="This week">
          <h2 className="sales-h3">This week against the targets</h2>
          {progress.pace.length === 0 ? (
            <Empty>No weekly targets set.</Empty>
          ) : (
            <div className="sales-pace-tiles">
              {progress.pace.map((p) => (
                <PaceTile key={p.metric} p={p} />
              ))}
            </div>
          )}
        </section>
      </div>

      <div className="sales-charts sales-charts-one">
        <StackedColumnChart
          title="People by stage"
          subtitle="as each week ended"
          categories={categories}
          keys={stages.map((s) => ({ key: s, label: stageLabel(s), className: `sales-sfill-${s}` }))}
          values={weeks.map((w) => stages.map((s) => w.people[s] ?? 0))}
          controls={<Toggle label="Cold" on={withCold} onChange={setWithCold} />}
        />
      </div>

      <h2 className="sales-h3 sales-progress-h">Done per week</h2>
      <div className="sales-charts sales-charts-three">
        {ACTIVITY.map((a) => (
          <ColumnChart
            key={a.key}
            title={a.label}
            categories={categories}
            series={[{ key: a.key, label: a.label, slot: 1, values: weeks.map((w) => w.activity[a.key] ?? 0) }]}
            format={count}
            exact={count}
            counts
            height={130}
          />
        ))}
      </div>

      <div className="sales-charts">
        <ColumnChart
          title="Moved up a stage"
          subtitle="people per week"
          categories={categories}
          series={[{ key: "advanced", label: "Moved up", slot: 1, values: weeks.map((w) => w.advanced) }]}
          format={count}
          exact={count}
          counts
        />
        <section className="sales-chart sales-movers" aria-label="Moved up this week">
          <div className="sales-chart-head">
            <span className="sales-chart-title">Moved up this week</span>
            <span className="sales-count">{movers.length}</span>
          </div>
          {movers.length === 0 ? (
            <Empty>Nobody moved up this week yet.</Empty>
          ) : (
            <ul className="sales-movers-list">
              {movers.map((m) => {
                const p = people.get(m.person_id);
                return (
                  <li key={`${m.person_id}-${m.to}`}>
                    {p ? (
                      <Link href={personHref(p.id)} className="sales-strong">
                        {p.name}
                      </Link>
                    ) : (
                      <span className="sales-muted">Removed person</span>
                    )}
                    <span className="sales-movers-step">
                      <StageChip stage={m.from} />
                      <span aria-label="to">→</span>
                      <StageChip stage={m.to} />
                    </span>
                  </li>
                );
              })}
            </ul>
          )}
        </section>
      </div>
    </>
  );
}

type Load = { kind: "loading" } | { kind: "error"; detail: string } | { kind: "ok"; progress: Progress; key: string };

export function ProgressScreen() {
  const { route, setQuery, toast, state } = useSales();
  const segment = route.query.segment || "dream100";
  const wire = segment === "all" ? "" : segment;
  const [load, setLoad] = useState<Load>({ kind: "loading" });
  const fetchIt = useCallback(async () => {
    try {
      const progress = await salesApi.progress(wire, WEEKS);
      setLoad({ kind: "ok", progress, key: wire });
    } catch (e) {
      const detail = e instanceof Error ? e.message : "The progress report failed.";
      setLoad({ kind: "error", detail });
      toast({ text: detail, tone: "error" });
    }
  }, [wire, toast]);
  // Refetch when the segment changes and whenever the state does (a touch was logged).
  useEffect(() => {
    void fetchIt();
  }, [fetchIt, state]);

  return (
    <div className="sales-page">
      <div className="sales-filters">
        <h1 className="sales-h2">Progress</h1>
        <select aria-label="Segment" value={segment} onChange={(e) => setQuery({ segment: e.target.value === "dream100" ? "" : e.target.value })}>
          {SEGMENTS.map((s) => (
            <option key={s} value={s}>
              {segmentLabel(s)}
            </option>
          ))}
          <option value="all">All segments</option>
        </select>
        <span className="sales-filters-end sales-muted">last {WEEKS} weeks</span>
      </div>
      {load.kind === "loading" && <p className="sales-muted">Loading…</p>}
      {load.kind === "error" && <Empty>{load.detail}</Empty>}
      {load.kind === "ok" && <ProgressView progress={load.progress} />}
    </div>
  );
}
