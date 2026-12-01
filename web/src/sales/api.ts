// The fetch wrapper for /api/sales: JSON in and out, problem+json errors
// turned into a SalesError whose `detail` is what a toast shows.

import type {
  CompanyInput,
  EventInput,
  ImportInput,
  ImportResult,
  MoveInput,
  PassInput,
  PersonInput,
  PipelineReport,
  Progress,
  ProgressActivity,
  PushInput,
  PushResult,
  SalesState,
  Settings,
  SignalInput,
  Touch,
  TouchInput,
} from "./types";

export class SalesError extends Error {
  readonly status: number;
  readonly title: string;
  readonly detail: string;
  readonly code: string;

  constructor(status: number, title: string, detail: string, code: string) {
    super(detail || title || `HTTP ${status}`);
    this.name = "SalesError";
    this.status = status;
    this.title = title;
    this.detail = detail;
    this.code = code;
  }
}

/** problemOf: the error a failed response stands for — its problem+json when
 *  it carries one, else the status line. */
export function problemOf(status: number, statusText: string, body: string): SalesError {
  try {
    const p = JSON.parse(body) as { title?: unknown; detail?: unknown; code?: unknown };
    if (p && typeof p === "object") {
      const title = typeof p.title === "string" ? p.title : statusText;
      const detail = typeof p.detail === "string" && p.detail ? p.detail : title;
      const code = typeof p.code === "string" ? p.code : "";
      return new SalesError(status, title, detail || `HTTP ${status}`, code);
    }
  } catch {
    // not JSON
  }
  const text = body.trim().slice(0, 200);
  return new SalesError(status, statusText, text || statusText || `HTTP ${status}`, "");
}

type Fetch = typeof fetch;

export async function request<T>(
  method: string,
  path: string,
  body?: unknown,
  fetchImpl: Fetch = fetch,
): Promise<T> {
  const init: RequestInit = { method, headers: { Accept: "application/json" }, credentials: "same-origin" };
  if (body !== undefined) {
    init.body = JSON.stringify(body);
    init.headers = { ...init.headers, "Content-Type": "application/json" };
  }
  let res: Response;
  try {
    res = await fetchImpl(path, init);
  } catch (e) {
    throw new SalesError(0, "Network error", e instanceof Error ? e.message : "The server did not answer.", "network");
  }
  const text = await res.text();
  if (!res.ok) {
    throw problemOf(res.status, res.statusText, text);
  }
  return (text ? JSON.parse(text) : undefined) as T;
}

const enc = encodeURIComponent;

export const salesApi = {
  state: () => request<SalesState>("GET", "/api/sales/state").then(normalizeState),

  createCompany: (body: CompanyInput) => request<unknown>("POST", "/api/sales/companies", body),
  updateCompany: (id: string, body: CompanyInput) => request<unknown>("PATCH", `/api/sales/companies/${enc(id)}`, body),
  deleteCompany: (id: string) => request<unknown>("DELETE", `/api/sales/companies/${enc(id)}`),
  pass: (id: string, body: PassInput) => request<unknown>("POST", `/api/sales/companies/${enc(id)}/pass`, body),
  push: (id: string, body: PushInput) => request<PushResult>("POST", `/api/sales/companies/${enc(id)}/push`, body),

  createPerson: (body: PersonInput) => request<unknown>("POST", "/api/sales/people", body),
  updatePerson: (id: string, body: PersonInput) => request<unknown>("PATCH", `/api/sales/people/${enc(id)}`, body),
  deletePerson: (id: string) => request<unknown>("DELETE", `/api/sales/people/${enc(id)}`),
  movePerson: (id: string, body: MoveInput) => request<unknown>("POST", `/api/sales/people/${enc(id)}/move`, body),

  logTouch: (body: TouchInput) => request<Touch>("POST", "/api/sales/touches", body),
  deleteTouch: (id: string) => request<unknown>("DELETE", `/api/sales/touches/${enc(id)}`),

  createSignal: (body: SignalInput) => request<unknown>("POST", "/api/sales/signals", body),
  updateSignal: (id: string, body: Partial<SignalInput>) => request<unknown>("PATCH", `/api/sales/signals/${enc(id)}`, body),
  deleteSignal: (id: string) => request<unknown>("DELETE", `/api/sales/signals/${enc(id)}`),

  createEvent: (body: EventInput) => request<unknown>("POST", "/api/sales/events", body),
  updateEvent: (id: string, body: Partial<EventInput>) => request<unknown>("PATCH", `/api/sales/events/${enc(id)}`, body),
  deleteEvent: (id: string) => request<unknown>("DELETE", `/api/sales/events/${enc(id)}`),

  updateSettings: (body: Partial<Settings>) => request<unknown>("PATCH", "/api/sales/settings", body),
  importCsv: (body: ImportInput) => request<ImportResult>("POST", "/api/sales/import", body),
  /** progress: the weekly series of a segment ("" = every segment). */
  progress: (segment: string, weeks = 12) =>
    request<Progress>(
      "GET",
      `/api/sales/progress?${new URLSearchParams({ ...(segment ? { segment } : {}), weeks: String(weeks) }).toString()}`,
    ).then(normalizeProgress),
  pipeline: (refresh = false) =>
    request<PipelineReport>("GET", refresh ? "/api/sales/pipeline?refresh=1" : "/api/sales/pipeline"),
};

/** noAccess: the state answer that means this account has no sales seat. */
export function isNoAccess(e: unknown): boolean {
  return e instanceof SalesError && (e.status === 403 || e.status === 404);
}

/** isPipedriveOff: the pipeline answer that means Pipedrive is not connected. */
export function isPipedriveOff(e: unknown): boolean {
  return e instanceof SalesError && (e.status === 409 || e.status === 412) && e.code === "pipedriveNotConfigured";
}

// ---- tolerance: a list the server left out (or sent as null) is an empty one ----

const list = <T,>(v: readonly T[] | null | undefined): T[] => (Array.isArray(v) ? [...v] : []);

const NO_TARGETS: SalesState["settings"]["weekly_targets"] = { touches: 0, connections: 0, guest_invites: 0, offers: 0, meetings: 0 };

/** normalizeState: the state with every list present, so a screen never
 *  trips over a missing one. Values are the server's; nothing is derived. */
export function normalizeState(s: SalesState): SalesState {
  const today = s.today ?? ({} as SalesState["today"]);
  const settings = s.settings ?? ({} as SalesState["settings"]);
  return {
    ...s,
    settings: {
      ...settings,
      pipedrive: settings.pipedrive ?? {},
      weekly_targets: { ...NO_TARGETS, ...(settings.weekly_targets ?? {}) },
    },
    companies: list(s.companies).map((c) => ({ ...c, attention: list(c.attention), tags: c.tags ?? undefined })),
    people: list(s.people).map((p) => ({
      ...p,
      attention: list(p.attention),
      offer_reasons: list(p.offer_reasons),
      history: p.history ?? undefined,
      guest_invited: !!p.guest_invited,
    })),
    touches: list(s.touches),
    signals: list(s.signals),
    events: list(s.events),
    today: {
      ...today,
      batch: list(today.batch),
      ready: list(today.ready),
      quiet: list(today.quiet),
      offers: list(today.offers).map((o) => ({ ...o, reasons: list(o.reasons) })),
    },
  };
}

const NO_ACTIVITY: ProgressActivity = {
  our_touches: 0,
  reactions: 0,
  connect_sent: 0,
  connected: 0,
  guest_invites: 0,
  guests: 0,
  offers: 0,
  replies: 0,
  meetings: 0,
  pushed: 0,
};

export function normalizeProgress(p: Progress): Progress {
  return {
    ...p,
    weeks: list(p.weeks).map((w) => ({
      ...w,
      people: { ...(w.people ?? {}) } as Progress["weeks"][number]["people"],
      companies: w.companies ?? {},
      activity: { ...NO_ACTIVITY, ...(w.activity ?? {}) },
      advanced: w.advanced ?? 0,
    })),
    now: { ...p.now, by_stage: { ...(p.now?.by_stage ?? {}) } as Progress["now"]["by_stage"] },
    pace: list(p.pace),
    movers: list(p.movers),
  };
}
