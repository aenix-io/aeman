// A company's dossier: who it is, where it stands, its people, its timeline,
// and the hand-over to Pipedrive.

import { useState } from "react";

import { salesApi } from "../api";
import { AsyncButton, Chip, Empty, ExternalLink, RelDate, StageChip, linkedinUrl } from "../components";
import { Link, useSales } from "../context";
import { CompanyForm, MoveForm, PersonForm, PushForm, SignalForm } from "../forms";
import { segmentLabel } from "../kinds";
import { PeopleRows } from "../PeopleRows";
import { LogButton } from "../QuickLog";
import { dealUrl, routeHref } from "../routes";
import { Timeline } from "../Timeline";
import type { Person } from "../types";

type Open = null | "edit" | "push" | "person" | "signal" | { move: Person };

export function CompanyDossier({ id }: { id: string }) {
  const { state, companies, canWrite, run } = useSales();
  const [open, setOpen] = useState<Open>(null);
  const company = companies.get(id);
  if (!company) {
    return (
      <div className="sales-page">
        <Empty>
          This company is not on the list.{" "}
          <Link href={routeHref({ view: "companies", query: {} })}>Back to Companies</Link>
        </Empty>
      </div>
    );
  }
  const people = state.people.filter((p) => p.company_id === id && !p.alumni);
  const touches = state.touches.filter((t) => t.company_id === id);
  const signals = state.signals.filter((s) => s.company_id === id);
  const deal = dealUrl(state.pipedrive.url, company.pipedrive?.deal_id);
  // A demo or staging server reads Pipedrive but creates nothing there.
  const pushBlocker = state.pipedrive.read_only ? "Pipedrive is read-only on this server" : company.push_blocker;
  const canPush = company.can_push && !state.pipedrive.read_only;
  const pushed = !!company.pipedrive?.deal_id;

  return (
    <div className="sales-page">
      <header className="sales-dossier-head">
        <div className="sales-dossier-title">
          <h1>{company.name}</h1>
          <StageChip stage={company.stage} of="company" />
          <Chip>{segmentLabel(company.segment)}</Chip>
          {company.tier && <Chip>Tier {company.tier}</Chip>}
        </div>
        <div className="sales-dossier-meta">
          {company.domain && <ExternalLink href={`https://${company.domain.replace(/^https?:\/\//, "")}`}>{company.domain}</ExternalLink>}
          {company.linkedin && <ExternalLink href={linkedinUrl(company.linkedin)}>LinkedIn</ExternalLink>}
          {company.owner && <span className="sales-muted">Owner: {company.owner}</span>}
          <span className="sales-muted">
            Research: <RelDate at={company.researched_at} empty="never" />
          </span>
          <span className="sales-muted">
            People pass: <RelDate at={company.people_checked_at} empty="never" />
          </span>
        </div>
        <div className="sales-dossier-actions">
          {canWrite && (
            <>
              <button type="button" className="btn" onClick={() => setOpen("edit")}>
                Edit
              </button>
              <AsyncButton className="btn" onClick={() => run(() => salesApi.updateCompany(company.id, { parked: !company.parked }))}>
                {company.parked ? "Unpark" : "Park"}
              </AsyncButton>
              <LogButton kind="comment_company_post" companyId={company.id} className="btn">
                Commented on a company post
              </LogButton>
            </>
          )}
          <span className="sales-push">
            {pushed ? (
              deal ? (
                <ExternalLink href={deal} className="btn">
                  Deal in Pipedrive
                </ExternalLink>
              ) : (
                <span className="sales-muted">In Pipedrive (deal {company.pipedrive?.deal_id})</span>
              )
            ) : (
              canWrite && (
                <>
                  <button type="button" className="btn btn-primary" disabled={!canPush} onClick={() => setOpen("push")}>
                    Push to Pipedrive
                  </button>
                  {!canPush && pushBlocker && <span className="sales-blocker">{pushBlocker}</span>}
                </>
              )
            )}
          </span>
        </div>
      </header>

      {(company.research_note || company.notes) && (
        <div className="sales-notes">
          {company.research_note && (
            <div>
              <h2 className="sales-h3">Research note</h2>
              <p>{company.research_note}</p>
            </div>
          )}
          {company.notes && (
            <div>
              <h2 className="sales-h3">Notes</h2>
              <p>{company.notes}</p>
            </div>
          )}
        </div>
      )}

      <section className="sales-section" aria-label="People">
        <div className="sales-section-head">
          <h2 className="sales-h2">
            People <span className="sales-count">{people.length}</span>
          </h2>
          {canWrite && (
            <button type="button" className="btn" onClick={() => setOpen("person")}>
              Add person
            </button>
          )}
        </div>
        <PeopleRows
          people={people}
          showRole
          empty={<Empty>No people tracked here yet.</Empty>}
          extra={(p) =>
            canWrite && (
              <button type="button" className="btn sales-btn-sm sales-btn-quiet" onClick={() => setOpen({ move: p })}>
                Left
              </button>
            )
          }
        />
      </section>

      <Timeline
        touches={touches}
        signals={signals}
        action={
          canWrite && (
            <button type="button" className="btn" onClick={() => setOpen("signal")}>
              Add signal
            </button>
          )
        }
      />

      {open === "edit" && <CompanyForm company={company} onClose={() => setOpen(null)} />}
      {open === "push" && <PushForm company={company} onClose={() => setOpen(null)} />}
      {open === "person" && <PersonForm companyId={company.id} onClose={() => setOpen(null)} />}
      {open === "signal" && <SignalForm companyId={company.id} onClose={() => setOpen(null)} />}
      {open && typeof open === "object" && <MoveForm person={open.move} onClose={() => setOpen(null)} />}
    </div>
  );
}
