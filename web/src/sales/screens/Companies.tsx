// Companies: every target company with its stage, people, last touch and the
// two weekly passes; filters in the query string.

import { useMemo, useState } from "react";

import { AttentionMark, Chip, DataTable, Empty, Quiet, RelDate, StageChip, useSort, type Column } from "../components";
import { Link, useSales } from "../context";
import { CompanyForm } from "../forms";
import { attentionLabel, COMPANY_ATTENTION, COMPANY_STAGES, PERSON_ATTENTION, SEGMENTS, kindLabel, segmentLabel, stageLabel } from "../kinds";
import { companyHref, routeHref } from "../routes";
import { companySortValue, filterCompanies } from "../tables";
import type { Company } from "../types";

export function Toggle({ label, on, onChange }: { label: string; on: boolean; onChange: (on: boolean) => void }) {
  return (
    <label className="sales-toggle">
      <input type="checkbox" checked={on} onChange={(e) => onChange(e.target.checked)} />
      {label}
    </label>
  );
}

/** The attention filter: "" everything, "any" anything wanted, or one code. */
export function AttentionFilter({ value, of, onChange }: { value: string; of: "person" | "company"; onChange: (v: string) => void }) {
  const codes = of === "company" ? COMPANY_ATTENTION : PERSON_ATTENTION;
  return (
    <select aria-label="Attention" value={value} onChange={(e) => onChange(e.target.value)}>
      <option value="">Any attention state</option>
      <option value="any">Needs attention</option>
      {codes.map((c) => (
        <option key={c} value={c}>
          {attentionLabel(c, of)}
        </option>
      ))}
    </select>
  );
}

export function CompaniesScreen() {
  const { state, route, setQuery, navigate, canWrite } = useSales();
  const q = route.query;
  const sort = useSort("name");
  const [adding, setAdding] = useState(false);
  const stale = state.settings.stale_days;
  const owners = useMemo(
    () => [...new Set(state.companies.map((c) => c.owner).filter((o): o is string => !!o))].sort(),
    [state.companies],
  );
  const rows = filterCompanies(state.companies, q, stale);

  const columns: Column<Company>[] = [
    {
      key: "name",
      label: "Company",
      sort: (c) => companySortValue(c, "name"),
      render: (c) => (
        <Link href={companyHref(c.id)} className="sales-strong">
          {c.name}
        </Link>
      ),
    },
    {
      key: "attention",
      label: "Attention",
      sort: (c) => companySortValue(c, "attention"),
      render: (c) => <AttentionMark attention={c.attention} of="company" />,
    },
    { key: "segment", label: "Segment", sort: (c) => companySortValue(c, "segment"), render: (c) => segmentLabel(c.segment) },
    { key: "stage", label: "Stage", sort: (c) => companySortValue(c, "stage"), render: (c) => <StageChip stage={c.stage} of="company" /> },
    {
      key: "people",
      label: "People",
      numeric: true,
      sort: (c) => companySortValue(c, "people"),
      render: (c) => (
        <span title={`${c.engaged_count} engaged of ${c.people_count}`}>
          {c.engaged_count}/{c.people_count}
        </span>
      ),
    },
    {
      key: "last",
      label: "Last touch",
      sort: (c) => companySortValue(c, "last"),
      render: (c) =>
        c.last_touch ? (
          <span className="sales-last">
            <RelDate at={c.last_touch.at} />
            <span className="sales-muted">
              {" "}
              · {c.last_touch.by ?? "?"} · {kindLabel(c.last_touch.kind)}
            </span>
          </span>
        ) : (
          <span className="sales-muted">—</span>
        ),
    },
    { key: "quiet", label: "Quiet", numeric: true, sort: (c) => companySortValue(c, "quiet"), render: (c) => <Quiet days={c.quiet_days} /> },
    {
      key: "signal",
      label: "Latest signal",
      className: "sales-ellipsis",
      sort: (c) => companySortValue(c, "signal"),
      render: (c) =>
        c.last_signal ? (
          <span title={c.last_signal.title}>
            <RelDate at={c.last_signal.at} /> <span className="sales-muted">· {c.last_signal.title}</span>
          </span>
        ) : (
          <span className="sales-muted">—</span>
        ),
    },
    { key: "research", label: "Research", sort: (c) => companySortValue(c, "research"), render: (c) => <RelDate at={c.researched_at} /> },
    {
      key: "people_pass",
      label: "People pass",
      sort: (c) => companySortValue(c, "people_pass"),
      render: (c) => <RelDate at={c.people_checked_at} />,
    },
  ];

  const filtered = Object.keys(q).some((k) => k !== "sort" && k !== "dir");
  return (
    <div className="sales-page">
      <div className="sales-filters">
        <select aria-label="Segment" value={q.segment ?? ""} onChange={(e) => setQuery({ segment: e.target.value })}>
          <option value="">All segments</option>
          {SEGMENTS.map((s) => (
            <option key={s} value={s}>
              {segmentLabel(s)}
            </option>
          ))}
        </select>
        <select aria-label="Stage" value={q.stage ?? ""} onChange={(e) => setQuery({ stage: e.target.value })}>
          <option value="">All stages</option>
          {COMPANY_STAGES.map((s) => (
            <option key={s} value={s}>
              {stageLabel(s)}
            </option>
          ))}
        </select>
        <select aria-label="Owner" value={q.owner ?? ""} onChange={(e) => setQuery({ owner: e.target.value })}>
          <option value="">All owners</option>
          {owners.map((o) => (
            <option key={o} value={o}>
              {o}
            </option>
          ))}
        </select>
        <AttentionFilter value={q.attn ?? ""} of="company" onChange={(v) => setQuery({ attn: v })} />
        <Toggle label="Due today" on={q.due === "1"} onChange={(on) => setQuery({ due: on ? "1" : "" })} />
        <Toggle label={`Quiet ${stale}+ d`} on={q.quiet === "1"} onChange={(on) => setQuery({ quiet: on ? "1" : "" })} />
        <input
          type="search"
          className="sales-filter-text"
          placeholder="Name or domain"
          aria-label="Filter by name or domain"
          value={q.q ?? ""}
          onChange={(e) => setQuery({ q: e.target.value })}
        />
        <span className="sales-filters-end">
          <Chip>
            {rows.length} of {state.companies.length}
          </Chip>
          {canWrite && (
            <button type="button" className="btn btn-primary" onClick={() => setAdding(true)}>
              Add company
            </button>
          )}
        </span>
      </div>
      {state.companies.length === 0 ? (
        <div className="sales-empty-block">
          <Empty>No companies yet.</Empty>
          {canWrite && (
            <Link href={routeHref({ view: "import", query: {} })} className="btn btn-primary">
              Import from Apollo
            </Link>
          )}
        </div>
      ) : (
        <DataTable
          rows={rows}
          columns={columns}
          rowKey={(c) => c.id}
          sort={sort}
          onRowClick={(c) => navigate(companyHref(c.id))}
          rowClass={(c) => (c.parked ? "sales-row-dim" : undefined)}
          empty={filtered ? <Empty>No companies match these filters.</Empty> : undefined}
        />
      )}
      {adding && <CompanyForm onClose={() => setAdding(false)} />}
    </div>
  );
}
