// The quick log: the most used control. One press logs a touch for today;
// an optional row of date, URL and note applies when filled. After logging,
// a toast offers Undo for eight seconds.

import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";

import { salesApi } from "./api";
import { AsyncButton } from "./components";
import { useSales } from "./context";
import { KIND_GROUPS, kindLabel, stepIndex } from "./kinds";
import type { TouchInput, TouchKind } from "./types";

export const UNDO_MS = 8000;

/** useLogTouch: log a touch, refetch, and toast "Logged: … — Undo". */
export function useLogTouch(): (input: TouchInput) => Promise<boolean> {
  const { run, toast, people } = useSales();
  return async (input) => {
    const res = await run(() => salesApi.logTouch(input));
    if (!res.ok) {
      return false;
    }
    const touch = res.value;
    const who = input.person_id ? people.get(input.person_id)?.name : undefined;
    toast({
      text: `Logged: ${kindLabel(input.kind)}${who ? ` · ${who}` : ""}`,
      ms: UNDO_MS,
      action: touch?.id
        ? {
            label: "Undo",
            run: () => {
              void run(() => salesApi.deleteTouch(touch.id)).then((r) => {
                if (r.ok) {
                  toast({ text: "Touch removed" });
                }
              });
            },
          }
        : undefined,
    });
    return true;
  };
}

/** A one-press button that logs one kind (e.g. "Request sent"). */
export function LogButton({
  kind,
  personId,
  companyId,
  children,
  className = "btn sales-btn-sm",
}: {
  kind: TouchKind;
  personId?: string;
  companyId?: string;
  children: string;
  className?: string;
}) {
  const { canWrite } = useSales();
  const log = useLogTouch();
  if (!canWrite) {
    return null;
  }
  return (
    <AsyncButton className={className} onClick={() => log({ kind, person_id: personId, company_id: companyId })}>
      {children}
    </AsyncButton>
  );
}

export function QuickLog({ personId, companyId, name }: { personId?: string; companyId?: string; name?: string }) {
  const { canWrite } = useSales();
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  if (!canWrite) {
    return null;
  }
  return (
    <>
      <button
        ref={trigger}
        type="button"
        className="btn sales-btn-sm sales-ql-btn"
        aria-haspopup="dialog"
        aria-expanded={open}
        title={name ? `Log a touch with ${name}` : "Log a touch"}
        onClick={(e) => {
          e.stopPropagation();
          setOpen((o) => !o);
        }}
      >
        Log
      </button>
      {open && (
        <QuickLogPopover
          anchor={trigger.current}
          personId={personId}
          companyId={companyId}
          name={name}
          onClose={(refocus) => {
            setOpen(false);
            if (refocus) {
              trigger.current?.focus();
            }
          }}
        />
      )}
    </>
  );
}

function QuickLogPopover({
  anchor,
  personId,
  companyId,
  name,
  onClose,
}: {
  anchor: HTMLElement | null;
  personId?: string;
  companyId?: string;
  name?: string;
  onClose: (refocus: boolean) => void;
}) {
  const log = useLogTouch();
  const ref = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState<{ top: number; left: number }>({ top: -9999, left: -9999 });
  const [pending, setPending] = useState<TouchKind | null>(null);
  const [at, setAt] = useState("");
  const [url, setUrl] = useState("");
  const [note, setNote] = useState("");

  useLayoutEffect(() => {
    if (!anchor || !ref.current) {
      return;
    }
    const a = anchor.getBoundingClientRect();
    const p = ref.current.getBoundingClientRect();
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const left = Math.max(8, Math.min(a.right - p.width, vw - p.width - 8));
    const below = a.bottom + 4;
    const top = below + p.height > vh - 8 ? Math.max(8, a.top - p.height - 4) : below;
    setPos({ top, left });
  }, [anchor]);

  useEffect(() => {
    ref.current?.querySelector<HTMLButtonElement>("[data-kind]")?.focus();
    const onDown = (e: MouseEvent) => {
      const t = e.target as Node;
      if (ref.current?.contains(t) || anchor?.contains(t)) {
        return;
      }
      onClose(false);
    };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
  }, [anchor, onClose]);

  const pick = async (kind: TouchKind) => {
    if (pending) {
      return;
    }
    setPending(kind);
    const ok = await log({
      kind,
      person_id: personId,
      company_id: companyId,
      at: at || undefined,
      url: url.trim() || undefined,
      note: note.trim() || undefined,
    });
    setPending(null);
    if (ok) {
      onClose(true);
    }
  };

  const onKey = (e: KeyboardEvent) => {
    if (e.key === "Escape") {
      e.stopPropagation();
      onClose(true);
      return;
    }
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp") {
      return;
    }
    const buttons = Array.from(ref.current?.querySelectorAll<HTMLButtonElement>("[data-kind]") ?? []);
    const i = buttons.indexOf(document.activeElement as HTMLButtonElement);
    if (i < 0 && (e.target as HTMLElement).tagName === "INPUT") {
      return;
    }
    e.preventDefault();
    buttons[stepIndex(i < 0 ? 0 : i, e.key === "ArrowDown" ? 1 : -1, buttons.length)]?.focus();
  };

  return (
    <div
      ref={ref}
      className="sales-ql"
      role="dialog"
      aria-label={name ? `Log a touch with ${name}` : "Log a touch"}
      style={{ top: pos.top, left: pos.left }}
      onKeyDown={onKey}
      onClick={(e) => e.stopPropagation()}
    >
      <div className="sales-ql-groups">
        {KIND_GROUPS.map((g) => (
          <div key={g.title} className="sales-ql-group" role="group" aria-label={g.title}>
            <div className="sales-ql-title">{g.title}</div>
            {g.options.map((o) => (
              <button
                key={o.kind}
                type="button"
                data-kind={o.kind}
                className={`sales-ql-kind${pending === o.kind ? " sales-pending" : ""}`}
                disabled={pending !== null}
                aria-busy={pending === o.kind || undefined}
                onClick={() => void pick(o.kind)}
              >
                {o.label}
              </button>
            ))}
          </div>
        ))}
      </div>
      <div className="sales-ql-extra">
        <input type="date" aria-label="Date (today when empty)" value={at} onChange={(e) => setAt(e.target.value)} />
        <input type="url" placeholder="URL" aria-label="URL" value={url} onChange={(e) => setUrl(e.target.value)} />
        <input type="text" placeholder="Note" aria-label="Note" value={note} onChange={(e) => setNote(e.target.value)} />
      </div>
    </div>
  );
}
