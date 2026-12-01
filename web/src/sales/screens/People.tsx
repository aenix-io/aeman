// People: everyone tracked, filtered and sorted; and Alumni, the people who
// left a tracked company and stay with us.

import { useState } from "react";

import {
  AttentionMark,
  Chip,
  DataTable,
  Empty,
  LinkedInIcon,
  Quiet,
  RelDate,
  StageChip,
  TouchCount,
  useSort,
  type Column,
} from "../components";
import { Link, useSales } from "../context";
import { absoluteDate } from "../format";
import { PersonForm } from "../forms";
import { PERSON_STAGES, ROLES, SEGMENTS, kindLabel, roleLabel, segmentLabel, stageLabel } from "../kinds";
import { QuickLog } from "../QuickLog";
import { companyHref, personHref } from "../routes";
import { companyName, filterPeople, lastLeft, personSortValue, sortRows } from "../tables";
import type { Person } from "../types";
import { AttentionFilter, Toggle } from "./Companies";

function CompanyCell({ p }: { p: Person }) {
  const { companies } = useSales();
  const co = p.company_id ? companies.get(p.company_id) : undefined;
  if (co) {
    return <Link href={companyHref(co.id)}>{co.name}</Link>;
  }
  return <span className="sales-muted">{p.employer ?? "—"}</span>;
}

function LastTouchCell({ p }: { p: Person }) {
  if (!p.last_touch) {
    return <span className="sales-muted">—</span>;
  }
  return (
    <span title={kindLabel(p.last_touch.kind)}>
      <RelDate at={p.last_touch.at} />
      {p.last_touch.by && <span className="sales-muted"> · {p.last_touch.by}</span>}
    </span>
  );
}

export function PeopleScreen() {
  const { state, companies, route, setQuery, navigate, canWrite } = useSales();
  const q = route.query;
  const sort = useSort("name");
  const [adding, setAdding] = useState(false);
  const rows = filterPeople(state.people, companies, q);
  const sv = (key: string) => (p: Person) => personSortValue(p, key, companies);

  const columns: Column<Person>[] = [
    {
      key: "name",
      label: "Name",
      sort: sv("name"),
      render: (p) => (
        <Link href={personHref(p.id)} className="sales-strong">
          {p.name}
        </Link>
      ),
    },
    { key: "company", label: "Company", sort: sv("company"), render: (p) => <CompanyCell p={p} /> },
    { key: "title", label: "Title", className: "sales-ellipsis", sort: sv("title"), render: (p) => <span title={p.title}>{p.title}</span> },
    { key: "role", label: "Role", sort: sv("role"), render: (p) => roleLabel(p.role) },
    { key: "stage", label: "Stage", sort: sv("stage"), render: (p) => <StageChip stage={p.stage} /> },
    { key: "attention", label: "Attention", sort: sv("attention"), render: (p) => <AttentionMark attention={p.attention} /> },
    {
      key: "touches",
      label: "Ours / theirs",
      numeric: true,
      sort: sv("touches"),
      render: (p) => <TouchCount ours={p.our_touches} theirs={p.their_reactions} />,
    },
    { key: "last", label: "Last touch", sort: sv("last"), render: (p) => <LastTouchCell p={p} /> },
    { key: "quiet", label: "Quiet", numeric: true, sort: sv("quiet"), render: (p) => <Quiet days={p.quiet_days} /> },
    { key: "next", label: "Next step", className: "sales-next", sort: sv("next"), render: (p) => p.next_step },
    {
      key: "act",
      label: "",
      className: "sales-actions",
      render: (p) => (
        <>
          <QuickLog personId={p.id} companyId={p.company_id} name={p.name} />
          <LinkedInIcon href={p.linkedin} />
        </>
      ),
    },
  ];

  return (
    <div className="sales-page">
      <div className="sales-filters">
        <select aria-label="Stage" value={q.stage ?? ""} onChange={(e) => setQuery({ stage: e.target.value })}>
          <option value="">All stages</option>
          {PERSON_STAGES.map((s) => (
            <option key={s} value={s}>
              {stageLabel(s)}
            </option>
          ))}
        </select>
        <select aria-label="Company segment" value={q.segment ?? ""} onChange={(e) => setQuery({ segment: e.target.value })}>
          <option value="">All segments</option>
          {SEGMENTS.map((s) => (
            <option key={s} value={s}>
              {segmentLabel(s)}
            </option>
          ))}
        </select>
        <select aria-label="Role" value={q.role ?? ""} onChange={(e) => setQuery({ role: e.target.value })}>
          <option value="">All roles</option>
          {ROLES.map((r) => (
            <option key={r} value={r}>
              {roleLabel(r)}
            </option>
          ))}
        </select>
        <AttentionFilter value={q.attn ?? ""} of="person" onChange={(v) => setQuery({ attn: v })} />
        <Toggle label="Gone quiet" on={q.quiet === "1"} onChange={(on) => setQuery({ quiet: on ? "1" : "" })} />
        <Toggle label="Ready to connect" on={q.ready === "1"} onChange={(on) => setQuery({ ready: on ? "1" : "" })} />
        <Toggle label="Has reasons" on={q.reasons === "1"} onChange={(on) => setQuery({ reasons: on ? "1" : "" })} />
        <Toggle label="Alumni" on={q.alumni === "1"} onChange={(on) => setQuery({ alumni: on ? "1" : "" })} />
        <input
          type="search"
          className="sales-filter-text"
          placeholder="Name, title, company"
          aria-label="Filter by name, title or company"
          value={q.q ?? ""}
          onChange={(e) => setQuery({ q: e.target.value })}
        />
        <span className="sales-filters-end">
          <Chip>
            {rows.length} of {state.people.length}
          </Chip>
          {canWrite && (
            <button type="button" className="btn btn-primary" onClick={() => setAdding(true)}>
              Add person
            </button>
          )}
        </span>
      </div>
      <DataTable
        rows={rows}
        columns={columns}
        rowKey={(p) => p.id}
        sort={sort}
        onRowClick={(p) => navigate(personHref(p.id))}
        empty={<Empty>{state.people.length === 0 ? "No people yet." : "No people match these filters."}</Empty>}
      />
      {adding && <PersonForm onClose={() => setAdding(false)} />}
    </div>
  );
}

export function AlumniScreen() {
  const { state, companies, navigate } = useSales();
  const sort = useSort("left", "desc");
  const rows = state.people.filter((p) => p.alumni);
  const sv = (key: string) => (p: Person) => personSortValue(p, key, companies);
  const columns: Column<Person>[] = [
    {
      key: "name",
      label: "Name",
      sort: sv("name"),
      render: (p) => (
        <Link href={personHref(p.id)} className="sales-strong">
          {p.name}
        </Link>
      ),
    },
    {
      key: "leftco",
      label: "Left",
      sort: (p) => lastLeft(p)?.company_name,
      render: (p) => {
        const h = lastLeft(p);
        if (!h) {
          return <span className="sales-muted">—</span>;
        }
        return h.company_id && companies.has(h.company_id) ? (
          <Link href={companyHref(h.company_id)}>{h.company_name}</Link>
        ) : (
          h.company_name
        );
      },
    },
    {
      key: "left",
      label: "When",
      sort: sv("left"),
      render: (p) => {
        const until = lastLeft(p)?.until;
        return until ? <span title={absoluteDate(until)}>{until.slice(0, 7)}</span> : <span className="sales-muted">—</span>;
      },
    },
    { key: "now", label: "Now at", sort: (p) => companyName(p, companies), render: (p) => <CompanyCell p={p} /> },
    { key: "stage", label: "Stage", sort: sv("stage"), render: (p) => <StageChip stage={p.stage} /> },
    { key: "last", label: "Last touch", sort: sv("last"), render: (p) => <LastTouchCell p={p} /> },
    { key: "quiet", label: "Quiet", numeric: true, sort: sv("quiet"), render: (p) => <Quiet days={p.quiet_days} /> },
    {
      key: "act",
      label: "",
      className: "sales-actions",
      render: (p) => (
        <>
          <QuickLog personId={p.id} companyId={p.company_id} name={p.name} />
          <LinkedInIcon href={p.linkedin} />
        </>
      ),
    },
  ];
  return (
    <div className="sales-page">
      <DataTable
        rows={sortRows(rows, sv("name"), "asc")}
        columns={columns}
        rowKey={(p) => p.id}
        sort={sort}
        onRowClick={(p) => navigate(personHref(p.id))}
        empty={<Empty>Nobody has left a tracked company yet.</Empty>}
      />
    </div>
  );
}
