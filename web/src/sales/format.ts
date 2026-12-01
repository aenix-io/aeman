// Formatting for the sales module: days relative to the server's "today",
// compact money in the report currency, percentages and axis tops. Pure.

const MINUS = "−";
const WEEKDAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

function dayNumber(iso: string): number | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(iso);
  if (!m) {
    return null;
  }
  return Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3])) / 86_400_000;
}

/** dayDiff: whole calendar days from `from` to `to` (positive when `from` is earlier). */
export function dayDiff(from: string, to: string): number {
  const a = dayNumber(from);
  const b = dayNumber(to);
  if (a === null || b === null) {
    return 0;
  }
  return Math.round(b - a);
}

/** relativeDay: "today", "yesterday", "3 d ago", "tomorrow", "in 10 d". */
export function relativeDay(iso: string | undefined, today: string): string {
  if (!iso || dayNumber(iso) === null) {
    return "";
  }
  const d = dayDiff(iso, today);
  if (d === 0) {
    return "today";
  }
  if (d === 1) {
    return "yesterday";
  }
  if (d === -1) {
    return "tomorrow";
  }
  return d > 0 ? `${d} d ago` : `in ${-d} d`;
}

/** absoluteDate: "Sat, 28 Nov 2026" — the exact day behind a relative one. */
export function absoluteDate(iso: string | undefined): string {
  if (!iso) {
    return "";
  }
  const n = dayNumber(iso);
  if (n === null) {
    return iso;
  }
  const d = new Date(n * 86_400_000);
  return `${WEEKDAYS[d.getUTCDay()]}, ${d.getUTCDate()} ${MONTHS[d.getUTCMonth()]} ${d.getUTCFullYear()}`;
}

/** monthLabel: a forecast or monthly bucket in words ("Dec 2026", "Overdue"). */
export function monthLabel(bucket: string): string {
  const m = /^(\d{4})-(\d{2})$/.exec(bucket);
  if (m) {
    return `${MONTHS[Number(m[2]) - 1]} ${m[1]}`;
  }
  switch (bucket) {
    case "overdue":
      return "Overdue";
    case "later":
      return "Later";
    case "undated":
      return "No date";
    default:
      return bucket;
  }
}

const symbolCache = new Map<string, string>();

function currencyPrefix(currency: string): string {
  const cached = symbolCache.get(currency);
  if (cached !== undefined) {
    return cached;
  }
  let prefix = `${currency} `;
  try {
    const parts = new Intl.NumberFormat("en-US", {
      style: "currency",
      currency,
      currencyDisplay: "narrowSymbol",
    }).formatToParts(0);
    const sym = parts.find((p) => p.type === "currency")?.value ?? currency;
    prefix = /^[A-Za-z]{2,}$/.test(sym) ? `${sym} ` : sym;
  } catch {
    // an unknown code: print it as is
  }
  symbolCache.set(currency, prefix);
  return prefix;
}

function trimZero(s: string): string {
  return s.endsWith(".0") ? s.slice(0, -2) : s;
}

/** formatMoney: compact money — €950, $3.4k, $340k, €1.2M. */
export function formatMoney(value: number, currency: string): string {
  const sign = value < 0 ? MINUS : "";
  const abs = Math.abs(value);
  let body: string;
  if (abs < 1000) {
    body = String(Math.round(abs));
  } else if (abs < 1_000_000 && Math.round(abs / 1000) < 1000) {
    const k = abs / 1000;
    body = `${k < 10 ? trimZero(k.toFixed(1)) : String(Math.round(k))}k`;
  } else if (abs < 1_000_000_000) {
    body = `${trimZero((abs / 1_000_000).toFixed(1))}M`;
  } else {
    body = `${trimZero((abs / 1_000_000_000).toFixed(1))}B`;
  }
  return `${sign}${currencyPrefix(currency)}${body}`;
}

/** formatMoneyExact: the whole amount, for the title attribute behind a compact one. */
export function formatMoneyExact(value: number, currency: string): string {
  const sign = value < 0 ? MINUS : "";
  const body = Math.round(Math.abs(value)).toLocaleString("en-US");
  return `${sign}${currencyPrefix(currency)}${body}`;
}

/** formatPercent: a 0–1 ratio as a whole percent, a dash when there is none. */
export function formatPercent(ratio: number | null | undefined): string {
  if (ratio === null || ratio === undefined || Number.isNaN(ratio)) {
    return "—";
  }
  return `${Math.round(ratio * 100)}%`;
}

export interface Change {
  text: string;
  direction: "up" | "down" | "flat";
}

/** signedChange: the relative change of `now` against `before`, signed. */
export function signedChange(now: number, before: number): Change {
  if (before === 0) {
    return now === 0 ? { text: "0%", direction: "flat" } : { text: "new", direction: now > 0 ? "up" : "down" };
  }
  const pct = Math.round(((now - before) / Math.abs(before)) * 100);
  if (pct === 0) {
    return { text: "0%", direction: "flat" };
  }
  return pct > 0 ? { text: `+${pct}%`, direction: "up" } : { text: `${MINUS}${-pct}%`, direction: "down" };
}

/** niceMax: an axis top at or above `v` — 1, 2, 2.5 or 5 times a power of ten. */
export function niceMax(v: number): number {
  if (!(v > 0)) {
    return 1;
  }
  const pow = 10 ** Math.floor(Math.log10(v));
  for (const m of [1, 2, 2.5, 5, 10]) {
    if (m * pow >= v - 1e-9) {
      return m * pow;
    }
  }
  return 10 * pow;
}

/** compactNumber: an axis tick in full under 10,000, compact above (10K, 2.5M). */
export function compactNumber(v: number): string {
  const abs = Math.abs(v);
  if (abs < 10_000) {
    return Math.round(v).toLocaleString("en-US");
  }
  if (abs < 1_000_000) {
    return `${trimZero((v / 1000).toFixed(1))}K`;
  }
  return `${trimZero((v / 1_000_000).toFixed(1))}M`;
}
