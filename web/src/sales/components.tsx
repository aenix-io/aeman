// Small building blocks shared by the sales screens: stage chips, dates,
// buttons with a pending state, dialogs that trap focus, sortable tables.

import {
  useEffect,
  useId,
  useRef,
  useState,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
} from "react";

import { useSales } from "./context";
import { absoluteDate, relativeDay } from "./format";
import { attentionLabel, stageLabel } from "./kinds";
import { sortRows, type Dir, type SortValue } from "./tables";
import type { Attention, CompanyStage, PersonStage } from "./types";

export function StageChip({ stage, of = "person" }: { stage: PersonStage | CompanyStage; of?: "person" | "company" }) {
  return (
    <span className={`sales-chip sales-stage sales-stage-${of}-${stage}`}>
      <span className="sales-chip-dot" aria-hidden="true" />
      {stageLabel(stage)}
    </span>
  );
}

/** The ring an attention code is drawn with on the map, as a 14px glyph. */
export function AttentionRing({ code, of = "person", size = 14 }: { code?: Attention; of?: "person" | "company"; size?: number }) {
  const c = size / 2;
  return (
    <svg className="sales-attn-glyph" width={size} height={size} viewBox={`0 0 ${size} ${size}`} aria-hidden="true">
      <circle className={code ? `sales-attn-${of}-${code}` : "sales-attn-none"} cx={c} cy={c} r={c - 2.5} />
    </svg>
  );
}

/** The most urgent attention as a ring and words; every code in the title. */
export function AttentionMark({
  attention,
  of = "person",
  words = true,
}: {
  attention: readonly Attention[] | undefined;
  of?: "person" | "company";
  words?: boolean;
}) {
  const list = attention ?? [];
  if (list.length === 0) {
    return <span className="sales-muted" aria-label="Nothing wanted">—</span>;
  }
  const all = list.map((a) => attentionLabel(a, of)).join(", ");
  return (
    <span className="sales-attn" title={all}>
      <AttentionRing code={list[0]} of={of} />
      {words ? <span>{attentionLabel(list[0], of)}</span> : <span className="sales-sr">{all}</span>}
      {words && list.length > 1 && <span className="sales-muted">+{list.length - 1}</span>}
    </span>
  );
}

export function Chip({ children, title }: { children: ReactNode; title?: string }) {
  return (
    <span className="sales-chip" title={title}>
      {children}
    </span>
  );
}

/** A day relative to the server's today, the exact day in its title. */
export function RelDate({ at, empty = "—" }: { at?: string; empty?: string }) {
  const { today } = useSales();
  if (!at) {
    return <span className="sales-muted">{empty}</span>;
  }
  return (
    <time dateTime={at.slice(0, 10)} title={absoluteDate(at)}>
      {relativeDay(at, today)}
    </time>
  );
}

/** Quiet days, in the danger colour at the stale threshold. */
export function Quiet({ days }: { days: number | null }) {
  const { state } = useSales();
  if (days === null) {
    return <span className="sales-muted">—</span>;
  }
  const stale = days >= state.settings.stale_days;
  return (
    <span className={stale ? "sales-quiet-stale" : undefined} title={stale ? "Gone quiet" : undefined}>
      {days} d
    </span>
  );
}

/** A button that shows a pending state while its promise runs. */
export function AsyncButton({
  onClick,
  children,
  className = "btn",
  disabled,
  title,
  pendingText,
}: {
  onClick: () => Promise<unknown>;
  children: ReactNode;
  className?: string;
  disabled?: boolean;
  title?: string;
  pendingText?: string;
}) {
  const [pending, setPending] = useState(false);
  const alive = useRef(true);
  useEffect(
    () => () => {
      alive.current = false;
    },
    [],
  );
  const click = async (e: MouseEvent) => {
    e.stopPropagation();
    if (pending) {
      return;
    }
    setPending(true);
    try {
      await onClick();
    } finally {
      if (alive.current) {
        setPending(false);
      }
    }
  };
  return (
    <button
      type="button"
      className={`${className}${pending ? " sales-pending" : ""}`}
      onClick={click}
      disabled={disabled || pending}
      aria-busy={pending || undefined}
      title={title}
    >
      {pending && pendingText ? pendingText : children}
    </button>
  );
}

/** A destructive action that asks once in place: the first press arms it. */
export function ConfirmButton({
  onConfirm,
  label,
  confirmLabel = "Delete?",
  className = "sales-icon-btn",
  title,
}: {
  onConfirm: () => Promise<unknown>;
  label: ReactNode;
  confirmLabel?: string;
  className?: string;
  title?: string;
}) {
  const [armed, setArmed] = useState(false);
  useEffect(() => {
    if (!armed) {
      return;
    }
    const t = window.setTimeout(() => setArmed(false), 4000);
    return () => window.clearTimeout(t);
  }, [armed]);
  if (!armed) {
    return (
      <button
        type="button"
        className={className}
        title={title}
        aria-label={title}
        onClick={(e) => {
          e.stopPropagation();
          setArmed(true);
        }}
      >
        {label}
      </button>
    );
  }
  return (
    <AsyncButton className="btn sales-btn-danger sales-btn-sm" onClick={onConfirm}>
      {confirmLabel}
    </AsyncButton>
  );
}

export function ExternalLink({ href, children, className, title }: { href: string; children: ReactNode; className?: string; title?: string }) {
  return (
    <a href={href} target="_blank" rel="noopener noreferrer" className={className} title={title}>
      {children}
    </a>
  );
}

export function linkedinUrl(v: string): string {
  if (/^https?:\/\//i.test(v)) {
    return v;
  }
  return `https://${v.replace(/^\/+/, "")}`;
}

export function LinkedInIcon({ href }: { href?: string }) {
  if (!href) {
    return <span className="sales-li-none" aria-hidden="true" />;
  }
  return (
    <ExternalLink href={linkedinUrl(href)} className="sales-li" title="Open LinkedIn in a new tab">
      <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true" fill="currentColor">
        <path d="M2 2.9A1.4 1.4 0 1 1 4.8 2.9 1.4 1.4 0 0 1 2 2.9ZM2.2 5.6h2.4V14H2.2V5.6Zm3.9 0h2.3v1.1h.1c.3-.6 1.1-1.3 2.3-1.3 2.4 0 2.9 1.6 2.9 3.7V14h-2.4v-4.3c0-1 0-2.3-1.4-2.3s-1.6 1.1-1.6 2.2V14H6.1V5.6Z" />
      </svg>
      <span className="sales-sr">LinkedIn</span>
    </ExternalLink>
  );
}

const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

/** A modal dialog: focus moves in and is trapped, Esc closes, focus returns. */
export function Dialog({
  title,
  onClose,
  children,
  footer,
  wide,
}: {
  title: string;
  onClose: () => void;
  children: ReactNode;
  footer?: ReactNode;
  wide?: boolean;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const titleId = useId();
  useEffect(() => {
    const before = document.activeElement as HTMLElement | null;
    const first = ref.current?.querySelector<HTMLElement>("[data-autofocus]") ?? ref.current?.querySelector<HTMLElement>(FOCUSABLE);
    first?.focus();
    return () => before?.focus?.();
  }, []);
  const onKey = (e: KeyboardEvent) => {
    if (e.key === "Escape") {
      e.stopPropagation();
      onClose();
      return;
    }
    if (e.key !== "Tab" || !ref.current) {
      return;
    }
    const items = Array.from(ref.current.querySelectorAll<HTMLElement>(FOCUSABLE));
    if (items.length === 0) {
      return;
    }
    const first = items[0];
    const last = items[items.length - 1];
    if (e.shiftKey && document.activeElement === first) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault();
      first.focus();
    }
  };
  return (
    <div className="sales-scrim" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div
        ref={ref}
        className={`sales-dialog${wide ? " sales-dialog-wide" : ""}`}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        onKeyDown={onKey}
      >
        <div className="sales-dialog-head">
          <h2 id={titleId}>{title}</h2>
          <button type="button" className="sales-icon-btn" onClick={onClose} aria-label="Close">
            ×
          </button>
        </div>
        <div className="sales-dialog-body">{children}</div>
        {footer && <div className="sales-dialog-foot">{footer}</div>}
      </div>
    </div>
  );
}

export function Field({ label, children, wide }: { label: string; children: ReactNode; wide?: boolean }) {
  return (
    <label className={`sales-field${wide ? " sales-field-wide" : ""}`}>
      <span className="sales-field-label">{label}</span>
      {children}
    </label>
  );
}

export function Empty({ children }: { children: ReactNode }) {
  return <p className="sales-empty">{children}</p>;
}

export function Segmented<T extends string>({
  value,
  options,
  onChange,
  label,
}: {
  value: T;
  options: readonly { value: T; label: string }[];
  onChange: (v: T) => void;
  label: string;
}) {
  return (
    <div className="sales-seg" role="group" aria-label={label}>
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          className={o.value === value ? "sales-seg-on" : undefined}
          aria-pressed={o.value === value}
          onClick={() => onChange(o.value)}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

// ---- tables ----

export interface Column<T> {
  key: string;
  label: string;
  render: (row: T) => ReactNode;
  sort?: (row: T) => SortValue;
  numeric?: boolean;
  className?: string;
}

/** The sort of a table, kept in the query string (sort, dir) so a view can be linked. */
export function useSort(defaultKey: string, defaultDir: Dir = "asc"): {
  key: string;
  dir: Dir;
  set: (key: string) => void;
} {
  const { route, setQuery } = useSales();
  const key = route.query.sort || defaultKey;
  const dir: Dir = route.query.dir === "desc" || route.query.dir === "asc" ? route.query.dir : route.query.sort ? "asc" : defaultDir;
  const set = (k: string) => {
    const nextDir: Dir = k === key ? (dir === "asc" ? "desc" : "asc") : "asc";
    setQuery({ sort: k, dir: nextDir });
  };
  return { key, dir, set };
}

function interactive(target: EventTarget | null, stop: HTMLElement): boolean {
  let el = target as HTMLElement | null;
  while (el && el !== stop) {
    if (/^(A|BUTTON|INPUT|SELECT|TEXTAREA|LABEL)$/.test(el.tagName)) {
      return true;
    }
    el = el.parentElement;
  }
  return false;
}

function mark(active: boolean, dir: Dir) {
  return (
    <span className="sales-sort-mark" aria-hidden="true">
      {active ? (dir === "asc" ? "▲" : "▼") : "\u00a0"}
    </span>
  );
}

export function DataTable<T>({
  rows,
  columns,
  rowKey,
  onRowClick,
  sort,
  empty,
  rowClass,
}: {
  rows: readonly T[];
  columns: readonly Column<T>[];
  rowKey: (row: T) => string;
  onRowClick?: (row: T) => void;
  sort?: { key: string; dir: Dir; set: (key: string) => void };
  empty?: ReactNode;
  rowClass?: (row: T) => string | undefined;
}) {
  const col = sort ? columns.find((c) => c.key === sort.key && c.sort) : undefined;
  const sorted = col?.sort && sort ? sortRows(rows, col.sort, sort.dir) : rows;
  if (rows.length === 0 && empty) {
    return <div className="sales-table-empty">{empty}</div>;
  }
  return (
    <div className="sales-table-wrap">
      <table className="sales-table">
        <thead>
          <tr>
            {columns.map((c) => {
              const active = sort?.key === c.key && !!c.sort;
              return (
                <th
                  key={c.key}
                  className={`${c.numeric ? "sales-num " : ""}${c.className ?? ""}`}
                  aria-sort={active ? (sort?.dir === "asc" ? "ascending" : "descending") : undefined}
                  scope="col"
                >
                  {c.sort && sort ? (
                    <button type="button" className="sales-th-btn" onClick={() => sort.set(c.key)}>
                      {c.numeric && mark(active, sort.dir)}
                      {c.label}
                      {!c.numeric && mark(active, sort.dir)}
                    </button>
                  ) : (
                    c.label
                  )}
                </th>
              );
            })}
          </tr>
        </thead>
        <tbody>
          {sorted.map((r) => (
            <tr
              key={rowKey(r)}
              className={`${onRowClick ? "sales-row-link " : ""}${rowClass?.(r) ?? ""}`}
              onClick={
                onRowClick
                  ? (e) => {
                      if (!interactive(e.target, e.currentTarget)) {
                        onRowClick(r);
                      }
                    }
                  : undefined
              }
            >
              {columns.map((c) => (
                <td key={c.key} className={`${c.numeric ? "sales-num " : ""}${c.className ?? ""}`}>
                  {c.render(r)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** Touches/reactions as "3 / 1", spelled out in the title. */
export function TouchCount({ ours, theirs }: { ours: number; theirs: number }) {
  return (
    <span title={`${ours} touches of ours, ${theirs} reactions of theirs`}>
      {ours} / {theirs}
    </span>
  );
}
