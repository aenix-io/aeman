// Pipeline: what Pipedrive says about the deals — the headline numbers, how
// value sits on the stages, what came in, what was won and lost, what is
// expected to close when, and the deals worth a look this week.

import { useCallback, useEffect, useState, type ReactNode } from "react";

import { isPipedriveOff, salesApi } from "../api";
import { BarChart, ColumnChart } from "../charts";
import { AsyncButton, Empty, ExternalLink, RelDate } from "../components";
import { Link, useSales } from "../context";
import { absoluteDate, formatMoney, formatMoneyExact, formatPercent, monthLabel, signedChange, type Change } from "../format";
import { companyHref } from "../routes";
import type { PipelineReport, ReportDeal } from "../types";

function Tile({
  label,
  value,
  exact,
  sub,
  change,
  upIsGood = true,
}: {
  label: string;
  value: string;
  exact?: string;
  sub?: ReactNode;
  change?: Change & { against: string };
  upIsGood?: boolean;
}) {
  const good = change && change.direction !== "flat" && (change.direction === "up") === upIsGood;
  return (
    <div className="sales-tile">
      <span className="sales-tile-label">{label}</span>
      <span className="sales-tile-value" title={exact}>
        {value}
      </span>
      {(sub || change) && (
        <span className="sales-tile-sub">
          {sub}
          {change && (
            <span className={change.direction === "flat" ? "sales-muted" : good ? "sales-delta-good" : "sales-delta-bad"}>
              {sub ? " · " : ""}
              {change.direction === "up" ? "▲ " : change.direction === "down" ? "▼ " : ""}
              {change.text} {change.against}
            </span>
          )}
        </span>
      )}
    </div>
  );
}

function deals(n: number): string {
  return `${n} ${n === 1 ? "deal" : "deals"}`;
}

function weekLabel(iso: string): string {
  const d = absoluteDate(iso).split(", ")[1] ?? iso;
  return d.split(" ").slice(0, 2).join(" ");
}

function DealTable({
  title,
  rows,
  currency,
  dateLabel,
  reason,
  empty,
}: {
  title: string;
  rows: readonly ReportDeal[];
  currency: string;
  dateLabel: string;
  reason?: boolean;
  empty: string;
}) {
  return (
    <section className="sales-deal-list" aria-label={title}>
      <h2 className="sales-h3">
        {title} <span className="sales-count">{rows.length}</span>
      </h2>
      {rows.length === 0 ? (
        <Empty>{empty}</Empty>
      ) : (
        <div className="sales-table-wrap">
          <table className="sales-table sales-table-compact">
            <thead>
              <tr>
                <th scope="col">Deal</th>
                <th scope="col">Stage</th>
                {reason && <th scope="col">Reason</th>}
                <th scope="col" className="sales-num">
                  Value
                </th>
                <th scope="col">{dateLabel}</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((d) => (
                <tr key={d.id}>
                  <td className="sales-ellipsis">
                    {d.company_id ? (
                      <Link href={companyHref(d.company_id)} className="sales-strong">
                        {d.title}
                      </Link>
                    ) : d.url ? (
                      <ExternalLink href={d.url}>{d.title}</ExternalLink>
                    ) : (
                      d.title
                    )}
                    {d.org && <span className="sales-muted"> · {d.org}</span>}
                  </td>
                  <td>
                    {d.stage ?? "—"}
                    {d.status !== "open" && <span className="sales-muted"> · {d.status}</span>}
                  </td>
                  {reason && <td className="sales-ellipsis">{d.lost_reason || <span className="sales-muted">—</span>}</td>}
                  <td className="sales-num" title={formatMoneyExact(d.value, currency)}>
                    {formatMoney(d.value, currency)}
                  </td>
                  <td>
                    <RelDate at={d.at} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

export function PipelineView({ report }: { report: PipelineReport }) {
  const cur = report.currency;
  const fm = (v: number) => formatMoney(v, cur);
  const fx = (v: number) => formatMoneyExact(v, cur);
  const t = report.totals;
  return (
    <>
      <div className="sales-tiles">
        <Tile
          label="Open pipeline"
          value={fm(t.open_value)}
          exact={fx(t.open_value)}
          sub={deals(t.open_count)}
          change={{ ...signedChange(t.open_value, t.open_value_30d_ago), against: "vs 30 d ago" }}
        />
        <Tile label="Weighted forecast" value={fm(t.weighted_value)} exact={fx(t.weighted_value)} />
        <Tile
          label="New pipeline, 30 d"
          value={fm(t.new_30d_value)}
          exact={fx(t.new_30d_value)}
          sub={deals(t.new_30d_count)}
          change={{ ...signedChange(t.new_30d_value, t.new_prev_30d_value), against: "vs previous 30 d" }}
        />
        <Tile label="Won, 30 d" value={fm(t.won_30d_value)} exact={fx(t.won_30d_value)} sub={deals(t.won_30d_count)} />
        <Tile label="Lost, 30 d" value={fm(t.lost_30d_value)} exact={fx(t.lost_30d_value)} sub={deals(t.lost_30d_count)} />
        <Tile label="Win rate, 90 d" value={formatPercent(t.win_rate_90d)} />
        <Tile label="Days to win" value={t.avg_days_to_win === null ? "—" : String(Math.round(t.avg_days_to_win))} sub="average" />
        <Tile label="Overdue" value={String(t.overdue_count)} sub={<span title={fx(t.overdue_value)}>{fm(t.overdue_value)}</span>} />
      </div>
      {report.unknown_currencies && report.unknown_currencies.length > 0 && (
        <p className="sales-muted sales-fx-note">
          Counted at par, no rate in the FX table: {report.unknown_currencies.join(", ")}.
        </p>
      )}

      <div className="sales-charts">
        {report.pipelines.map((p) => (
          <BarChart
            key={p.id}
            title={p.name}
            subtitle={
              <span title={fx(p.open_value)}>
                {fm(p.open_value)} open · {deals(p.open_count)}
              </span>
            }
            rows={p.stages.map((s) => ({
              key: String(s.id),
              label: s.name,
              value: s.value,
              note: deals(s.count),
              detail: `weighted ${fx(s.weighted)} at ${s.probability}%`,
            }))}
            format={fm}
            exact={fx}
          />
        ))}
        <ColumnChart
          title="New pipeline per week"
          categories={report.weekly_new.map((w) => weekLabel(w.week_start))}
          series={[{ key: "value", label: "New value", slot: 1, values: report.weekly_new.map((w) => w.value) }]}
          extra={(i) => deals(report.weekly_new[i]?.count ?? 0)}
          format={fm}
          exact={fx}
        />
        <ColumnChart
          title="Won and lost per month"
          categories={report.monthly.map((m) => monthLabel(m.month))}
          series={[
            { key: "won", label: "Won", slot: 1, values: report.monthly.map((m) => m.won_value) },
            { key: "lost", label: "Lost", slot: 2, values: report.monthly.map((m) => m.lost_value) },
          ]}
          extra={(i) => `${report.monthly[i]?.won_count ?? 0} won, ${report.monthly[i]?.lost_count ?? 0} lost`}
          format={fm}
          exact={fx}
        />
        <ColumnChart
          title="Forecast by close month"
          categories={report.forecast.map((f) => monthLabel(f.bucket))}
          series={[
            { key: "value", label: "Value", slot: 1, values: report.forecast.map((f) => f.value) },
            { key: "weighted", label: "Weighted", slot: 2, values: report.forecast.map((f) => f.weighted) },
          ]}
          extra={(i) => deals(report.forecast[i]?.count ?? 0)}
          format={fm}
          exact={fx}
        />
      </div>

      <div className="sales-deal-lists">
        <DealTable title="Moved this week" rows={report.moved} currency={cur} dateLabel="Moved" empty="No deal changed stage this week." />
        <DealTable title="Lost recently" rows={report.lost_recent} currency={cur} dateLabel="Lost" reason empty="No deals lost in the last 30 days." />
        <DealTable title="Overdue" rows={report.overdue} currency={cur} dateLabel="Expected close" empty="No open deal is past its close date." />
        <DealTable title="From this module" rows={report.from_sales} currency={cur} dateLabel="Updated" empty="No deal has come from here yet." />
      </div>
    </>
  );
}

type Load = { kind: "loading" } | { kind: "off" } | { kind: "error"; detail: string } | { kind: "ok"; report: PipelineReport };

export function PipelineScreen() {
  const { toast } = useSales();
  const [load, setLoad] = useState<Load>({ kind: "loading" });
  const fetchReport = useCallback(
    async (refresh: boolean) => {
      try {
        const report = await salesApi.pipeline(refresh);
        setLoad({ kind: "ok", report });
      } catch (e) {
        if (isPipedriveOff(e)) {
          setLoad({ kind: "off" });
          return;
        }
        const detail = e instanceof Error ? e.message : "The pipeline report failed.";
        setLoad((prev) => (prev.kind === "ok" ? prev : { kind: "error", detail }));
        toast({ text: detail, tone: "error" });
      }
    },
    [toast],
  );
  useEffect(() => {
    void fetchReport(false);
  }, [fetchReport]);

  return (
    <div className="sales-page">
      <div className="sales-filters">
        <h1 className="sales-h2">Pipedrive pipeline</h1>
        <span className="sales-filters-end">
          {load.kind === "ok" && (
            <span className="sales-muted" title={load.report.generated_at}>
              Updated {new Date(load.report.generated_at).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" })}
            </span>
          )}
          {load.kind !== "off" && (
            <AsyncButton onClick={() => fetchReport(true)} pendingText="Refreshing…">
              Refresh
            </AsyncButton>
          )}
        </span>
      </div>
      {load.kind === "loading" && <p className="sales-muted">Loading the report…</p>}
      {load.kind === "off" && (
        <div className="sales-center-note">
          <p>Pipedrive is not connected.</p>
          <p className="sales-muted">
            Set <code>AEMAN_PIPEDRIVE_TOKEN</code> and <code>AEMAN_PIPEDRIVE_DOMAIN</code> on the server.
          </p>
        </div>
      )}
      {load.kind === "error" && <Empty>{load.detail}</Empty>}
      {load.kind === "ok" && <PipelineView report={load.report} />}
    </div>
  );
}
