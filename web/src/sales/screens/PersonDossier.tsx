// A person's dossier: who they are, where they stand on the eight stages,
// what to do next, and every touch and signal that names them.

import { useState } from "react";

import { Chip, Empty, ExternalLink, Quiet, RelDate, linkedinUrl } from "../components";
import { Link, useSales } from "../context";
import { absoluteDate } from "../format";
import { MoveForm, PersonForm } from "../forms";
import { PERSON_STAGES, roleLabel, stageLabel } from "../kinds";
import { QuickLog } from "../QuickLog";
import { companyHref, routeHref } from "../routes";
import { Timeline } from "../Timeline";
import type { PersonStage } from "../types";

export function StageStepper({ stage }: { stage: PersonStage }) {
  const at = PERSON_STAGES.indexOf(stage);
  return (
    <ol className="sales-stepper" aria-label="Stage">
      {PERSON_STAGES.map((s, i) => (
        <li
          key={s}
          className={`sales-step sales-stage-person-${s}${i < at ? " sales-step-past" : ""}${i === at ? " sales-step-now" : ""}`}
          aria-current={i === at ? "step" : undefined}
        >
          <span className="sales-step-dot" aria-hidden="true" />
          <span className="sales-step-label">{stageLabel(s)}</span>
        </li>
      ))}
    </ol>
  );
}

const BEFORE_CONNECTED = new Set<PersonStage>(["cold", "warming", "ready", "invited"]);

export function PersonDossier({ id }: { id: string }) {
  const { state, people, companies, canWrite } = useSales();
  const [open, setOpen] = useState<null | "edit" | "move">(null);
  const person = people.get(id);
  if (!person) {
    return (
      <div className="sales-page">
        <Empty>
          This person is not on the list. <Link href={routeHref({ view: "people", query: {} })}>Back to People</Link>
        </Empty>
      </div>
    );
  }
  const company = person.company_id ? companies.get(person.company_id) : undefined;
  const touches = state.touches.filter((t) => t.person_id === id);
  const signals = state.signals.filter((s) => s.person_id === id);
  const st = state.settings;

  return (
    <div className="sales-page">
      <header className="sales-dossier-head">
        <div className="sales-dossier-title">
          <h1>{person.name}</h1>
          {person.alumni && <Chip>Alumni</Chip>}
          {person.role && <Chip>{roleLabel(person.role)}</Chip>}
        </div>
        <div className="sales-dossier-meta">
          {person.title && <span>{person.title}</span>}
          {company ? (
            <Link href={companyHref(company.id)}>{company.name}</Link>
          ) : (
            person.employer && <span>{person.employer}</span>
          )}
          {person.location && <span className="sales-muted">{person.location}</span>}
          {person.linkedin && <ExternalLink href={linkedinUrl(person.linkedin)}>LinkedIn</ExternalLink>}
          {person.email && <a href={`mailto:${person.email}`}>{person.email}</a>}
          {person.owner && <span className="sales-muted">Owner: {person.owner}</span>}
        </div>
        {person.history && person.history.length > 0 && (
          <div className="sales-dossier-meta">
            <span className="sales-muted">Before:</span>
            {person.history.map((h, i) => (
              <span key={i} title={h.until ? `Until ${absoluteDate(h.until)}` : undefined}>
                {h.company_id && companies.has(h.company_id) ? (
                  <Link href={companyHref(h.company_id)}>{h.company_name}</Link>
                ) : (
                  h.company_name
                )}
                {h.title && <span className="sales-muted"> · {h.title}</span>}
                {h.until && <span className="sales-muted"> · until {h.until.slice(0, 7)}</span>}
              </span>
            ))}
          </div>
        )}
        <div className="sales-dossier-actions">
          <QuickLog personId={person.id} companyId={person.company_id} name={person.name} />
          {canWrite && (
            <>
              <button type="button" className="btn" onClick={() => setOpen("edit")}>
                Edit
              </button>
              <button type="button" className="btn" onClick={() => setOpen("move")}>
                Left the company
              </button>
            </>
          )}
        </div>
      </header>

      <StageStepper stage={person.stage} />

      <div className="sales-person-now">
        <div className="sales-next-step">
          <span className="sales-field-label">Next step</span>
          <p>{person.next_step || "—"}</p>
        </div>
        {BEFORE_CONNECTED.has(person.stage) && (
          <div className="sales-thresholds">
            <span>
              Public touches{" "}
              <strong>
                {person.our_touches} of {st.connect_after_touches}
              </strong>
            </span>
            <span>
              Reactions{" "}
              <strong>
                {person.their_reactions} of {st.connect_after_reactions}
              </strong>
            </span>
          </div>
        )}
        <div className="sales-thresholds">
          <span>
            Last touch <RelDate at={person.last_touch?.at} />
            {person.last_touch?.by && <span className="sales-muted"> · {person.last_touch.by}</span>}
          </span>
          <span>
            Quiet <Quiet days={person.quiet_days} />
          </span>
        </div>
      </div>

      {person.offer_reasons.length > 0 && (
        <section className="sales-section" aria-label="Reasons to write">
          <h2 className="sales-h2">Reasons to write</h2>
          <ul className="sales-reasons">
            {person.offer_reasons.map((r, i) => (
              <li key={i}>{r}</li>
            ))}
          </ul>
        </section>
      )}

      {person.notes && (
        <div className="sales-notes">
          <div>
            <h2 className="sales-h3">Notes</h2>
            <p>{person.notes}</p>
          </div>
        </div>
      )}

      <Timeline touches={touches} signals={signals} showPerson={false} showCompany />

      {open === "edit" && <PersonForm person={person} onClose={() => setOpen(null)} />}
      {open === "move" && <MoveForm person={person} onClose={() => setOpen(null)} />}
    </div>
  );
}
