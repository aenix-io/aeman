// Map: every company as a constellation — its logo in the middle, coloured by
// stage and ringed by what it wants; its people as dots around it, coloured by
// stage and ringed by what each wants. The tables are precise; this is the
// picture. A click on a company opens its summary on the right, a click on a
// person opens the dossier.

import { useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";

import { salesApi } from "../api";
import { AsyncButton, AttentionMark, AttentionRing, Empty, RelDate, StageChip } from "../components";
import { Link, useSales } from "../context";
import {
  COMPANY_ATTENTION,
  COMPANY_STAGES,
  PERSON_ATTENTION,
  PERSON_STAGES,
  SEGMENTS,
  attentionLabel,
  categoryLabel,
  segmentLabel,
  stageLabel,
} from "../kinds";
import { CENTER, CORE_R, DOT_R, HALO_R, MAX_DOTS, RING_R, dotPositions, initials, logoUrl, rayStart } from "../mapgeom";
import { LogButton, QuickLog } from "../QuickLog";
import { companyHref, personHref } from "../routes";
import { byAttention, mapCompanies } from "../tables";
import type { Company, Person } from "../types";
import { Toggle } from "./Companies";

function activate(e: KeyboardEvent, run: () => void) {
  if (e.key === "Enter" || e.key === " ") {
    e.preventDefault();
    run();
  }
}

function personWords(p: Person): string {
  return p.attention.length ? p.attention.map((a) => attentionLabel(a)).join(", ") : "nothing wanted";
}

// What each logo address turned out to be, so a card redrawn on every state
// refresh does not flash: true = a real icon, false = initials.
const logoSeen = new Map<string, boolean>();

/** useLogo: the icon's address once it is known to be a real one. The favicon
 *  service answers an unknown site with a 48×48 placeholder (and a 404 the
 *  page cannot read), so that size counts as no logo. */
function useLogo(src: string | undefined): string | undefined {
  const [, bump] = useState(0);
  useEffect(() => {
    if (!src || logoSeen.has(src) || typeof Image === "undefined") {
      return;
    }
    let alive = true;
    const img = new Image();
    img.onload = () => {
      logoSeen.set(src, img.naturalWidth > 0 && !(img.naturalWidth === 48 && img.naturalHeight === 48));
      if (alive) {
        bump((n) => n + 1);
      }
    };
    img.onerror = () => {
      logoSeen.set(src, false);
      if (alive) {
        bump((n) => n + 1);
      }
    };
    img.src = src;
    return () => {
      alive = false;
    };
  }, [src]);
  return src && logoSeen.get(src) ? src : undefined;
}

function Logo({ company }: { company: Company }) {
  const src = useLogo(logoUrl(company.domain));
  const size = 30;
  if (!src) {
    return (
      <text className="sales-map-initials" x={CENTER} y={CENTER} dy="0.35em" textAnchor="middle">
        {initials(company.name)}
      </text>
    );
  }
  return (
    <>
      <circle className="sales-map-logo-bg" cx={CENTER} cy={CENTER} r={size / 2 + 3} />
      <image
        href={src}
        x={CENTER - size / 2}
        y={CENTER - size / 2}
        width={size}
        height={size}
        style={{ clipPath: "circle(50%)" }}
        preserveAspectRatio="xMidYMid meet"
      />
    </>
  );
}

/** plotExtent: half the side of the square the dots of n people need. */
function plotExtent(n: number): number {
  const pos = dotPositions(Math.min(n, MAX_DOTS));
  const ring = pos.some((p) => p.ring === 1) ? RING_R[1] : pos.length > 0 ? RING_R[0] : HALO_R;
  return ring + DOT_R + 8;
}

function Constellation({
  company,
  people,
  extent,
  onOpen,
}: {
  company: Company;
  people: Person[];
  /** extent: half the plot's side, shared by the grid so every card is one size. */
  extent: number;
  onOpen: (id: string) => void;
}) {
  const { navigate } = useSales();
  const [hover, setHover] = useState<number | null>(null);
  const shown = byAttention(people).slice(0, MAX_DOTS);
  const pos = dotPositions(shown.length);
  const more = people.length - shown.length;
  const code = company.attention[0];
  const h = hover !== null ? shown[hover] : undefined;
  const hp = hover !== null ? pos[hover] : undefined;
  const open = () => onOpen(company.id);
  const side = extent * 2;
  const off = CENTER - extent; // plot coordinates are the card geometry's, shifted
  const label = `${company.name}: ${stageLabel(company.stage)}${company.attention.length ? `, ${company.attention.map((a) => attentionLabel(a, "company")).join(", ")}` : ""}. Open the summary`;

  return (
    <article className={`sales-map-card${code ? " sales-map-card-wants" : ""}`} aria-label={company.name}>
      <div className="sales-map-plot" style={{ width: side, height: side }} onMouseLeave={() => setHover(null)}>
        <svg width={side} height={side} viewBox={`${CENTER - extent} ${CENTER - extent} ${side} ${side}`}>
          {pos.map((p, i) => {
            const s = rayStart(p);
            return <line key={`r${i}`} className="sales-map-ray" x1={s.x} y1={s.y} x2={p.x} y2={p.y} />;
          })}
          <g
            className={`sales-map-core sales-mapco-${company.stage}`}
            role="button"
            tabIndex={0}
            aria-label={label}
            onClick={open}
            onKeyDown={(e) => activate(e, open)}
          >
            <title>{label}</title>
            {code && <circle className={`sales-map-halo sales-attn-company-${code}`} cx={CENTER} cy={CENTER} r={HALO_R} />}
            <circle className="sales-map-focus" cx={CENTER} cy={CENTER} r={HALO_R + 5} />
            <circle className="sales-map-disc" cx={CENTER} cy={CENTER} r={CORE_R} />
            <Logo company={company} />
          </g>
          {shown.map((p, i) => {
            const at = pos[i];
            const go = () => navigate(personHref(p.id));
            const a = p.attention[0];
            return (
              <g
                key={p.id}
                className={`sales-map-dot sales-mapst-${p.stage}`}
                role="link"
                tabIndex={0}
                aria-label={`${p.name}, ${p.title ?? ""}, ${stageLabel(p.stage)}, ${personWords(p)}. Next: ${p.next_step}`}
                onClick={go}
                onKeyDown={(e) => activate(e, go)}
                onMouseEnter={() => setHover(i)}
                onFocus={() => setHover(i)}
                onBlur={() => setHover(null)}
              >
                <circle className="sales-map-hit" cx={at.x} cy={at.y} r={DOT_R + 6} />
                <circle className="sales-map-focus" cx={at.x} cy={at.y} r={DOT_R + 6} />
                {a && <circle className={`sales-map-dot-ring sales-attn-person-${a}`} cx={at.x} cy={at.y} r={DOT_R + 3.5} />}
                <circle className="sales-map-dot-fill" cx={at.x} cy={at.y} r={DOT_R} />
                {(p.guest_invited || p.stage === "guest") && <circle className="sales-map-guest" cx={at.x} cy={at.y} r={2.4} />}
              </g>
            );
          })}
        </svg>
        {h && hp && (
          <div
            className="sales-tooltip sales-map-tip"
            role="presentation"
            style={{
              left: Math.max(-20, Math.min(side - 170, hp.x - off - 95)),
              top: hp.y > CENTER ? undefined : hp.y - off + 16,
              bottom: hp.y > CENTER ? side - (hp.y - off) + 16 : undefined,
            }}
          >
            <div className="sales-strong">{h.name}</div>
            {h.title && <div className="sales-muted">{h.title}</div>}
            <div className="sales-map-tip-row">
              <StageChip stage={h.stage} />
              {(h.guest_invited || h.stage === "guest") && <span className="sales-muted">{h.stage === "guest" ? "guest" : "invited as a guest"}</span>}
            </div>
            {h.attention.length > 0 && (
              <div className="sales-map-tip-row">
                <AttentionRing code={h.attention[0]} />
                <span>{personWords(h)}</span>
              </div>
            )}
            <div className="sales-muted">Next: {h.next_step}</div>
          </div>
        )}
      </div>
      <div className="sales-map-caption">
        <button type="button" className="sales-map-name" onClick={open} tabIndex={-1}>
          {company.name}
        </button>
        <span className={code ? `sales-map-want sales-map-want-${code}` : "sales-map-want sales-muted"}>
          {code ? attentionLabel(code, "company") : stageLabel(company.stage)}
          {company.attention.length > 1 && <span className="sales-muted"> +{company.attention.length - 1}</span>}
        </span>
        <span className="sales-muted sales-map-meta">
          {people.length === 0 ? "no people yet" : `${people.length} ${people.length === 1 ? "person" : "people"}`}
          {more > 0 && ` · ${more} not drawn`}
        </span>
      </div>
    </article>
  );
}

function Swatch({ className }: { className: string }) {
  return (
    <svg width="12" height="12" viewBox="0 0 12 12" aria-hidden="true" className="sales-legend-dot">
      <circle className={className} cx="6" cy="6" r="5" />
    </svg>
  );
}

function LegendGroup({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="sales-map-legend-group">
      <span className="sales-map-legend-title">{title}</span>
      <ul className="sales-legend sales-legend-wrap">{children}</ul>
    </div>
  );
}

function MapLegend() {
  return (
    <div className="sales-map-legend" aria-label="Legend">
      <LegendGroup title="Company">
        {COMPANY_STAGES.filter((s) => s !== "parked").map((s) => (
          <li key={s}>
            <Swatch className={`sales-legend-co sales-mapco-${s}`} />
            {stageLabel(s)}
          </li>
        ))}
      </LegendGroup>
      <LegendGroup title="Company ring">
        {COMPANY_ATTENTION.map((a) => (
          <li key={a}>
            <AttentionRing code={a} of="company" />
            {attentionLabel(a, "company")}
          </li>
        ))}
      </LegendGroup>
      <LegendGroup title="Person">
        {PERSON_STAGES.map((s) => (
          <li key={s}>
            <Swatch className={`sales-legend-person sales-mapst-${s}`} />
            {stageLabel(s)}
          </li>
        ))}
      </LegendGroup>
      <LegendGroup title="Person ring">
        {PERSON_ATTENTION.map((a) => (
          <li key={a}>
            <AttentionRing code={a} />
            {attentionLabel(a)}
          </li>
        ))}
        <li>
          <svg width="12" height="12" viewBox="0 0 12 12" aria-hidden="true">
            <circle className="sales-legend-guest-dot" cx="6" cy="6" r="5" />
            <circle className="sales-map-guest" cx="6" cy="6" r="2" />
          </svg>
          invited as a guest
        </li>
      </LegendGroup>
    </div>
  );
}

const FOCUSABLE = 'a[href], button:not([disabled]), input, select, textarea, [tabindex]:not([tabindex="-1"])';

export function MapPanel({ company, onClose }: { company: Company; onClose: () => void }) {
  const { state, canWrite, run, toast } = useSales();
  const ref = useRef<HTMLElement>(null);
  const people = byAttention(state.people.filter((p) => p.company_id === company.id && !p.alumni));
  const signals = state.signals
    .filter((s) => s.company_id === company.id)
    .sort((a, b) => b.at.localeCompare(a.at))
    .slice(0, 3);

  useEffect(() => {
    const before = document.activeElement as HTMLElement | null;
    ref.current?.querySelector<HTMLElement>(FOCUSABLE)?.focus();
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key === "Escape" && !document.querySelector(".sales-ql")) {
        onClose();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
      before?.focus?.();
    };
    // Only on open: the panel keeps its focus while the state refreshes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [company.id]);

  return (
    <aside ref={ref} className="sales-drawer" role="dialog" aria-modal="false" aria-label={`${company.name} summary`}>
      <header className="sales-drawer-head">
        <h2>{company.name}</h2>
        <button type="button" className="sales-icon-btn" aria-label="Close" onClick={onClose}>
          ×
        </button>
      </header>
      <div className="sales-drawer-body">
        <div className="sales-drawer-row">
          <StageChip stage={company.stage} of="company" />
          <span className="sales-muted">{segmentLabel(company.segment)}</span>
        </div>
        <div className="sales-drawer-row">
          {company.attention.length === 0 ? (
            <span className="sales-muted">Nothing wanted now</span>
          ) : (
            company.attention.map((a) => (
              <span key={a} className="sales-attn">
                <AttentionRing code={a} of="company" />
                {attentionLabel(a, "company")}
              </span>
            ))
          )}
        </div>
        {company.push_blocker && company.stage !== "pipedrive" && <p className="sales-muted sales-drawer-note">{company.push_blocker}</p>}
        <dl className="sales-drawer-dl">
          <dt>Research</dt>
          <dd>
            <RelDate at={company.researched_at} empty="never" />
          </dd>
          <dt>People pass</dt>
          <dd>
            <RelDate at={company.people_checked_at} empty="never" />
          </dd>
          <dt>Last touch</dt>
          <dd>
            <RelDate at={company.last_touch?.at} empty="none" />
          </dd>
        </dl>
        <div className="sales-drawer-actions">
          <Link href={companyHref(company.id)} className="btn btn-primary">
            Open dossier
          </Link>
          {canWrite && (
            <AsyncButton
              onClick={async () => {
                const r = await run(() => salesApi.pass(company.id, { people: true }));
                if (r.ok) {
                  toast({ text: `People checked · ${company.name}` });
                }
              }}
            >
              People checked
            </AsyncButton>
          )}
          <LogButton kind="comment_company_post" companyId={company.id} className="btn">
            Log company touch
          </LogButton>
        </div>

        <h3 className="sales-h3">Latest signals</h3>
        {signals.length === 0 ? (
          <Empty>No signals yet.</Empty>
        ) : (
          <ul className="sales-drawer-signals">
            {signals.map((s) => (
              <li key={s.id}>
                <span className="sales-muted">
                  <RelDate at={s.at} /> · {categoryLabel(s.category)}
                </span>
                {s.url ? (
                  <a href={s.url} target="_blank" rel="noopener noreferrer">
                    {s.title}
                  </a>
                ) : (
                  <span>{s.title}</span>
                )}
              </li>
            ))}
          </ul>
        )}

        <h3 className="sales-h3">
          People <span className="sales-count">{people.length}</span>
        </h3>
        {people.length === 0 ? (
          <Empty>No people tracked here.</Empty>
        ) : (
          <ul className="sales-drawer-people">
            {people.map((p) => (
              <li key={p.id}>
                <div className="sales-drawer-person">
                  <Link href={personHref(p.id)} className="sales-strong">
                    {p.name}
                  </Link>
                  <StageChip stage={p.stage} />
                  <AttentionMark attention={p.attention} words={false} />
                  <span className="sales-drawer-log">
                    <QuickLog personId={p.id} companyId={company.id} name={p.name} />
                  </span>
                </div>
                <div className="sales-muted sales-drawer-next">
                  {p.attention.length > 0 && <span className="sales-drawer-want">{personWords(p)} · </span>}
                  {p.next_step}
                </div>
              </li>
            ))}
          </ul>
        )}
      </div>
    </aside>
  );
}

export function MapScreen() {
  const { state, route, setQuery, companies } = useSales();
  const q = route.query;
  const segment = q.segment || "dream100";
  const attentionOnly = q.attn === "1";
  const [openId, setOpenId] = useState<string | null>(null);
  const list = mapCompanies(state.companies, segment, attentionOnly);
  const peopleOf = new Map<string, Person[]>();
  for (const p of state.people) {
    if (p.company_id && !p.alumni) {
      const l = peopleOf.get(p.company_id) ?? [];
      l.push(p);
      peopleOf.set(p.company_id, l);
    }
  }
  const open = openId ? companies.get(openId) : undefined;
  const wanting = list.filter((c) => c.attention.length > 0).length;
  const extent = Math.max(plotExtent(0), ...list.map((c) => plotExtent(peopleOf.get(c.id)?.length ?? 0)));

  return (
    <div className="sales-page">
      <div className="sales-filters">
        <select aria-label="Segment" value={segment} onChange={(e) => setQuery({ segment: e.target.value === "dream100" ? "" : e.target.value })}>
          {SEGMENTS.map((s) => (
            <option key={s} value={s}>
              {segmentLabel(s)}
            </option>
          ))}
          <option value="all">All segments</option>
        </select>
        <Toggle label="Needs attention only" on={attentionOnly} onChange={(on) => setQuery({ attn: on ? "1" : "" })} />
        <span className="sales-filters-end sales-muted">
          {list.length} {list.length === 1 ? "company" : "companies"} · {wanting} need attention
        </span>
      </div>
      <MapLegend />
      {list.length === 0 ? (
        <Empty>{attentionOnly ? "No company needs attention." : "No companies in this segment."}</Empty>
      ) : (
        <div className="sales-map-grid">
          {list.map((c) => (
            <Constellation key={c.id} company={c} people={peopleOf.get(c.id) ?? []} extent={extent} onOpen={setOpenId} />
          ))}
        </div>
      )}
      {open && <MapPanel company={open} onClose={() => setOpenId(null)} />}
    </div>
  );
}
