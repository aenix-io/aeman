// Today: the batch of companies due for the weekly pass, and the lists that
// say what to do now — ready to connect, reasons to write, invite as a
// guest, gone quiet.

import type { ReactNode } from "react";

import { salesApi } from "../api";
import { AsyncButton, Chip, Empty, Quiet, RelDate, StageChip } from "../components";
import { Link, useSales } from "../context";
import { absoluteDate } from "../format";
import { kindLabel, segmentLabel } from "../kinds";
import { PeopleRows } from "../PeopleRows";
import { LogButton, QuickLog } from "../QuickLog";
import { companyHref, personHref } from "../routes";
import { batchProgress, byAttention, isToday } from "../tables";
import type { Company, Person } from "../types";

function Stat({ label, value, href }: { label: string; value: string; href?: string }) {
  const body = (
    <>
      <span className="sales-stat-value">{value}</span>
      <span className="sales-stat-label">{label}</span>
    </>
  );
  return href ? (
    <a className="sales-stat" href={href}>
      {body}
    </a>
  ) : (
    <div className="sales-stat">{body}</div>
  );
}

function PassMarks({ company }: { company: Company }) {
  const { today, canWrite, run } = useSales();
  const researched = isToday(company.researched_at, today);
  const checked = isToday(company.people_checked_at, today);
  return (
    <div className="sales-pass">
      <span className={researched ? "sales-pass-done" : "sales-pass-open"} title={company.researched_at ? `Last research: ${absoluteDate(company.researched_at)}` : "Not researched yet"}>
        {researched ? "✓ " : ""}Research
        {!researched && company.researched_at && (
          <span className="sales-muted">
            {" "}
            · <RelDate at={company.researched_at} />
          </span>
        )}
      </span>
      {checked ? (
        <span className="sales-pass-done">✓ People checked</span>
      ) : canWrite ? (
        <AsyncButton className="btn sales-btn-sm" onClick={() => run(() => salesApi.pass(company.id, { people: true }))}>
          People checked
        </AsyncButton>
      ) : (
        <span className="sales-pass-open">People not checked</span>
      )}
    </div>
  );
}

function BatchCompany({ company, people }: { company: Company; people: Person[] }) {
  const { today } = useSales();
  const researchedToday = isToday(company.researched_at, today);
  return (
    <section className="sales-batch-co" aria-label={company.name}>
      <header className="sales-batch-head">
        <Link href={companyHref(company.id)} className="sales-batch-name">
          {company.name}
        </Link>
        <Chip>{segmentLabel(company.segment)}</Chip>
        <StageChip stage={company.stage} of="company" />
        <PassMarks company={company} />
      </header>
      {researchedToday && company.research_note && <p className="sales-research-note">{company.research_note}</p>}
      <PeopleRows people={people} empty={<Empty>No people tracked at {company.name}.</Empty>} />
    </section>
  );
}

function SideList({ title, count, children }: { title: string; count: number; children: ReactNode }) {
  return (
    <section className="sales-side-list" aria-label={title}>
      <h2>
        {title} <span className="sales-count">{count}</span>
      </h2>
      {children}
    </section>
  );
}

function PersonLine({ person }: { person: Person }) {
  const { companies } = useSales();
  const co = person.company_id ? companies.get(person.company_id) : undefined;
  return (
    <div className="sales-line-who">
      <Link href={personHref(person.id)} className="sales-strong">
        {person.name}
      </Link>
      <span className="sales-muted">
        {co ? (
          <Link href={companyHref(co.id)} className="sales-quiet-link">
            {co.name}
          </Link>
        ) : (
          person.employer
        )}
      </span>
    </div>
  );
}

export function TodayScreen() {
  const { state, companies, people, today } = useSales();
  const t = state.today;
  const progress = batchProgress(t.batch, companies, today);
  const batch = t.batch.map((id) => companies.get(id)).filter((c): c is Company => !!c);
  const peopleOf = (id: string) => state.people.filter((p) => p.company_id === id && !p.alumni);
  const ready = t.ready.map((id) => people.get(id)).filter((p): p is Person => !!p);
  const offers = t.offers.filter((o) => people.has(o.person_id));
  const quiet = t.quiet.map((id) => people.get(id)).filter((p): p is Person => !!p);
  const guests = byAttention(state.people.filter((p) => !p.alumni && p.attention.includes("invite_guest")));

  return (
    <div className="sales-page">
      <div className="sales-stats">
        <Stat label="companies passed today" value={`${progress.passed} of ${progress.total}`} />
        <Stat label="ready to connect" value={String(ready.length)} href="#sales-ready" />
        <Stat label="reasons to write" value={String(offers.length)} href="#sales-offers" />
        <Stat label="to invite as a guest" value={String(guests.length)} href="#sales-guests" />
        <Stat label="gone quiet" value={String(quiet.length)} href="#sales-quiet" />
      </div>
      <div className="sales-today">
        <div className="sales-today-main">
          <h2 className="sales-h2">
            Today's batch <span className="sales-muted">· {absoluteDate(t.date)}</span>
            {t.due_total > batch.length && <span className="sales-muted"> · {t.due_total} due in all</span>}
          </h2>
          {batch.length === 0 ? (
            <Empty>No companies are due today.</Empty>
          ) : (
            batch.map((c) => <BatchCompany key={c.id} company={c} people={peopleOf(c.id)} />)
          )}
        </div>
        <aside className="sales-today-side">
          <div id="sales-ready">
            <SideList title="Ready to connect" count={ready.length}>
              {ready.length === 0 ? (
                <Empty>Nobody is ready to connect.</Empty>
              ) : (
                <ul className="sales-lines">
                  {ready.map((p) => (
                    <li key={p.id}>
                      <PersonLine person={p} />
                      <span className="sales-muted sales-line-meta" title={`${p.our_touches} touches of ours, ${p.their_reactions} reactions of theirs`}>
                        {p.our_touches} / {p.their_reactions}
                      </span>
                      <LogButton kind="connect_sent" personId={p.id} companyId={p.company_id}>
                        Request sent
                      </LogButton>
                    </li>
                  ))}
                </ul>
              )}
            </SideList>
          </div>
          <div id="sales-offers">
            <SideList title="Reasons to write" count={offers.length}>
              {offers.length === 0 ? (
                <Empty>No reasons to write today.</Empty>
              ) : (
                <ul className="sales-lines">
                  {offers.map((o) => {
                    const p = people.get(o.person_id) as Person;
                    return (
                      <li key={p.id} className="sales-line-block">
                        <div className="sales-line-row">
                          <PersonLine person={p} />
                          <LogButton kind="offer" personId={p.id} companyId={p.company_id}>
                            Offer sent
                          </LogButton>
                        </div>
                        <ul className="sales-reasons">
                          {o.reasons.map((r, i) => (
                            <li key={i}>{r}</li>
                          ))}
                        </ul>
                      </li>
                    );
                  })}
                </ul>
              )}
            </SideList>
          </div>
          <div id="sales-guests">
            <SideList title="Invite as a guest" count={guests.length}>
              {guests.length === 0 ? (
                <Empty>Nobody to invite this week.</Empty>
              ) : (
                <ul className="sales-lines">
                  {guests.map((p) => (
                    <li key={p.id}>
                      <PersonLine person={p} />
                      <span className="sales-muted sales-line-meta" title={p.connected_at ? `Connected ${absoluteDate(p.connected_at)}` : undefined}>
                        {p.connected_at ? <RelDate at={p.connected_at} /> : null}
                      </span>
                      <LogButton kind="podcast_invite" personId={p.id} companyId={p.company_id}>
                        Invited to the podcast
                      </LogButton>
                    </li>
                  ))}
                </ul>
              )}
            </SideList>
          </div>
          <div id="sales-quiet">
            <SideList title="Gone quiet" count={quiet.length}>
              {quiet.length === 0 ? (
                <Empty>Nobody has gone quiet.</Empty>
              ) : (
                <ul className="sales-lines">
                  {quiet.map((p) => (
                    <li key={p.id}>
                      <PersonLine person={p} />
                      <span className="sales-line-meta">
                        <Quiet days={p.quiet_days} />
                        {p.last_touch && (
                          <span className="sales-muted" title={kindLabel(p.last_touch.kind)}>
                            {" "}
                            · {p.last_touch.by ?? "?"}
                          </span>
                        )}
                      </span>
                      <QuickLog personId={p.id} companyId={p.company_id} name={p.name} />
                    </li>
                  ))}
                </ul>
              )}
            </SideList>
          </div>
        </aside>
      </div>
    </div>
  );
}
