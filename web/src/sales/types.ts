// The wire shapes of /api/sales (docs/design/sales.md). The server derives
// every field below `// derived`; the client draws them and decides nothing.
// The Go side is pkg/sales (model.go, derive.go, report.go).

export type Segment = "dream100" | "integrator" | "foundation" | "industry" | "science" | "other";
export type Role = "champion" | "decision_maker" | "technical" | "influencer" | "user" | "other";
export type TouchKind =
  | "comment_post"
  | "same_thread"
  | "comment_company_post"
  | "like"
  | "email"
  | "met"
  | "reacted"
  | "engaged"
  | "connect_sent"
  | "connect_accepted"
  | "message"
  | "offer"
  | "replied"
  | "meeting"
  | "commercial_reply"
  // the guest track: our podcast and our media
  | "podcast_invite"
  | "podcast_accepted"
  | "podcast_recorded"
  | "media_invite"
  | "media_accepted"
  | "media_published";
export type SignalCategory =
  | "news"
  | "funding"
  | "hiring"
  | "leadership"
  | "product"
  | "partnership"
  | "event"
  | "post"
  | "appearance"
  | "other";
export type PersonStage =
  | "cold"
  | "warming"
  | "ready"
  | "invited"
  | "connected"
  | "guest"
  | "pitched"
  | "replied"
  | "commercial";
export type CompanyStage =
  | "research"
  | "warming"
  | "connected"
  | "conversation"
  | "commercial"
  | "pipedrive"
  | "parked";

export interface PipedriveLink {
  org_id?: number;
  deal_id?: number;
  pushed_at?: string;
  pushed_by?: string;
}

export interface LastTouch {
  at: string; // YYYY-MM-DD
  by?: string;
  kind: TouchKind;
  person_id?: string;
}

// What wants doing, most urgent first (pkg/sales/derive.go, Attention*).
// A person: push | write | connect | invite_guest | quiet.
// A company: push | news | research | quiet.
export type Attention = "push" | "write" | "connect" | "invite_guest" | "quiet" | "news" | "research";

export interface Company {
  id: string;
  name: string;
  domain?: string;
  linkedin?: string;
  segment: Segment;
  tier?: number; // 1–3
  owner?: string;
  tags?: string[];
  notes?: string;
  apollo_id?: string;
  parked?: boolean;
  researched_at?: string;
  research_note?: string;
  people_checked_at?: string;
  pipedrive?: PipedriveLink;
  created_at?: string;
  created_by?: string;
  // derived
  stage: CompanyStage;
  people_count: number;
  engaged_count: number;
  last_touch?: LastTouch;
  quiet_days: number | null;
  last_signal?: { id: string; at: string; title: string };
  signals_30d: number;
  due: boolean;
  can_push: boolean;
  push_blocker?: string;
  attention: Attention[];
}

export interface Employment {
  company_id?: string;
  company_name: string;
  title?: string;
  until?: string;
}

export interface Person {
  id: string;
  name: string;
  title?: string;
  company_id?: string;
  employer?: string;
  role?: Role;
  linkedin?: string;
  email?: string;
  location?: string;
  apollo_id?: string;
  owner?: string;
  notes?: string;
  alumni?: boolean;
  history?: Employment[];
  created_at?: string;
  created_by?: string;
  // derived
  stage: PersonStage;
  our_touches: number;
  their_reactions: number;
  last_touch?: LastTouch;
  quiet_days: number | null;
  quiet: boolean;
  ready_to_connect: boolean;
  offer_reasons: string[];
  next_step: string;
  guest_invited: boolean;
  connected_at?: string;
  attention: Attention[];
}

export interface Touch {
  id: string;
  at: string;
  kind: TouchKind;
  person_id?: string;
  company_id?: string;
  by?: string;
  url?: string;
  note?: string;
}

export interface Signal {
  id: string;
  at: string;
  company_id: string;
  person_id?: string;
  person_name?: string;
  category: SignalCategory;
  format?: string; // talk | podcast | article | webinar | interview | video
  venue?: string;
  title: string;
  url?: string;
  summary?: string;
  relevance?: number; // 1–3
  source?: string; // agent | manual
  by?: string;
  created_at?: string;
}

export interface SalesEvent {
  id: string;
  name: string;
  date: string;
  end_date?: string;
  location?: string;
  url?: string;
  topics?: string[];
  notes?: string;
  created_at?: string;
}

export interface Settings {
  stale_days: number;
  connect_after_touches: number;
  connect_after_reactions: number;
  batch_size: number; // 0 = automatic
  research_cycle_days: number;
  offer_window_days: number;
  event_lookahead_days: number;
  research_rules: string;
  currency: string;
  fx?: Record<string, number>;
  pipedrive: { pipeline_id?: number; stage_id?: number; deal_title_suffix?: string };
  weekly_targets: { touches: number; connections: number; guest_invites: number; offers: number; meetings: number };
}

export interface Today {
  date: string;
  batch_size: number;
  batch: string[]; // company ids
  due_total: number;
  ready: string[]; // person ids
  offers: { person_id: string; reasons: string[] }[];
  quiet: string[]; // person ids, quietest first
}

export interface SalesState {
  settings: Settings;
  companies: Company[];
  people: Person[];
  touches: Touch[];
  signals: Signal[];
  events: SalesEvent[];
  today: Today;
  me: string; // the visitor's login
  can_write: boolean;
  pipedrive: { configured: boolean; url?: string; read_only?: boolean }; // url: https://<domain>.pipedrive.com; read_only: the hand-over is refused on this server
}

// Request bodies.
export interface CompanyInput {
  name?: string;
  domain?: string;
  linkedin?: string;
  segment?: Segment;
  tier?: number;
  owner?: string;
  tags?: string[];
  notes?: string;
  parked?: boolean;
}
export interface PersonInput {
  name?: string;
  title?: string;
  company_id?: string;
  employer?: string;
  role?: Role | "";
  linkedin?: string;
  email?: string;
  location?: string;
  owner?: string;
  notes?: string;
}
export interface TouchInput {
  kind: TouchKind;
  person_id?: string;
  company_id?: string; // required when person_id is absent (a company-page touch)
  at?: string; // default: today
  url?: string;
  note?: string;
}
export interface SignalInput {
  company_id: string;
  person_id?: string;
  person_name?: string;
  category: SignalCategory;
  format?: string;
  venue?: string;
  title: string;
  url?: string;
  summary?: string;
  relevance?: number;
  at?: string;
}
export interface EventInput {
  name: string;
  date: string;
  end_date?: string;
  location?: string;
  url?: string;
  topics?: string[];
  notes?: string;
}
export interface MoveInput {
  company_id?: string; // a tracked company
  employer?: string; // or an untracked one; neither = left, employer unknown
  title?: string;
}
export interface PassInput {
  research?: boolean;
  people?: boolean;
  note?: string;
}
export interface ImportInput {
  csv: string;
  segment: Segment;
  tier?: number;
  dry_run: boolean;
}
export interface ImportRow {
  action: "create" | "update" | "skip";
  kind: "company" | "person";
  name: string;
  company?: string;
  changes?: string[]; // fields an update fills
  reason?: string; // why skipped, or a warning ("works at X now — use Move")
}
export interface ImportResult {
  format: "people" | "companies";
  rows: ImportRow[];
  created: { companies: number; people: number };
  updated: { companies: number; people: number };
  skipped: number;
}
export interface PushInput {
  person_ids: string[];
}
export interface PushResult {
  org_id: number;
  deal_id: number;
  deal_url?: string;
}

// The Pipedrive report (GET /api/sales/pipeline).
export interface ReportDeal {
  id: number;
  title: string;
  org?: string;
  pipeline?: string;
  stage?: string;
  status: string;
  value: number;
  at?: string;
  lost_reason?: string;
  url?: string;
  company_id?: string;
}
export interface PipelineReport {
  generated_at: string;
  currency: string;
  totals: {
    open_value: number;
    open_count: number;
    weighted_value: number;
    open_value_30d_ago: number;
    new_30d_value: number;
    new_30d_count: number;
    new_prev_30d_value: number;
    new_prev_30d_count: number;
    won_30d_value: number;
    won_30d_count: number;
    lost_30d_value: number;
    lost_30d_count: number;
    win_rate_90d: number | null;
    avg_days_to_win: number | null;
    overdue_count: number;
    overdue_value: number;
  };
  pipelines: {
    id: number;
    name: string;
    open_value: number;
    open_count: number;
    stages: { id: number; name: string; probability: number; count: number; value: number; weighted: number }[];
  }[];
  weekly_new: { week_start: string; count: number; value: number }[];
  monthly: { month: string; won_value: number; won_count: number; lost_value: number; lost_count: number }[];
  forecast: { bucket: string; count: number; value: number; weighted: number }[]; // "overdue", "YYYY-MM"…, "later", "undated"
  moved: ReportDeal[];
  lost_recent: ReportDeal[];
  overdue: ReportDeal[];
  from_sales: ReportDeal[];
  unknown_currencies?: string[];
}

// Errors are problem+json: { title, status, detail, code }.

// GET /api/sales/progress?segment=dream100&weeks=12
export interface ProgressActivity {
  our_touches: number;
  reactions: number;
  connect_sent: number;
  connected: number;
  guest_invites: number;
  guests: number;
  offers: number;
  replies: number;
  meetings: number;
  pushed: number;
}
export interface ProgressWeek {
  week_start: string; // Monday
  people: Record<PersonStage, number>; // as the week ended
  companies: Partial<Record<CompanyStage, number>>;
  activity: ProgressActivity;
  advanced: number; // people who moved up a stage in the week
}
export interface Progress {
  segment: string;
  weeks: ProgressWeek[]; // oldest first, this week last
  now: {
    companies: number;
    engaged: number;
    connected: number;
    conversation: number;
    commercial: number;
    pipedrive: number;
    on_schedule: number;
    people: number;
    guests: number;
    by_stage: Record<PersonStage, number>;
  };
  pace: { metric: "touches" | "connections" | "guest_invites" | "offers" | "meetings"; done: number; target: number; expected: number }[];
  movers: { person_id: string; from: PersonStage; to: PersonStage }[];
}
