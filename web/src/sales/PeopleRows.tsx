// The compact people table shared by Today's batch and the company dossier.

import type { ReactNode } from "react";

import { DataTable, LinkedInIcon, Quiet, StageChip, TouchCount, type Column } from "./components";
import { Link, useSales } from "./context";
import { roleLabel } from "./kinds";
import { QuickLog } from "./QuickLog";
import { personHref } from "./routes";
import type { Person } from "./types";

export function PeopleRows({
  people,
  showRole,
  extra,
  empty,
}: {
  people: readonly Person[];
  showRole?: boolean;
  extra?: (p: Person) => ReactNode;
  empty?: ReactNode;
}) {
  const { navigate } = useSales();
  const columns: Column<Person>[] = [
    {
      key: "name",
      label: "Name",
      render: (p) => (
        <Link href={personHref(p.id)} className="sales-strong">
          {p.name}
        </Link>
      ),
    },
    { key: "title", label: "Title", className: "sales-ellipsis", render: (p) => <span title={p.title}>{p.title}</span> },
    ...(showRole ? [{ key: "role", label: "Role", render: (p: Person) => roleLabel(p.role) }] : []),
    { key: "stage", label: "Stage", render: (p) => <StageChip stage={p.stage} /> },
    {
      key: "touches",
      label: "Ours / theirs",
      numeric: true,
      render: (p) => <TouchCount ours={p.our_touches} theirs={p.their_reactions} />,
    },
    { key: "next", label: "Next step", className: "sales-next", render: (p) => p.next_step },
    { key: "quiet", label: "Quiet", numeric: true, render: (p) => <Quiet days={p.quiet_days} /> },
    {
      key: "act",
      label: "",
      className: "sales-actions",
      render: (p) => (
        <>
          <QuickLog personId={p.id} companyId={p.company_id} name={p.name} />
          <LinkedInIcon href={p.linkedin} />
          {extra?.(p)}
        </>
      ),
    },
  ];
  const fixed = columns.map((c) => ({ ...c, className: `sales-col-${c.key} ${c.className ?? ""}`.trim() }));
  return (
    <div className="sales-people-rows">
      <DataTable
        rows={people}
        columns={fixed}
        rowKey={(p) => p.id}
        onRowClick={(p) => navigate(personHref(p.id))}
        empty={empty}
      />
    </div>
  );
}
