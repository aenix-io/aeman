// Names on screen for the wire enums of /api/sales: touch kinds (and the two
// groups the quick log shows them in), stages, segments, roles, signal
// categories. Words only — what a kind does to a stage is the server's.

import type {
  Attention,
  CompanyStage,
  PersonStage,
  Role,
  Segment,
  SignalCategory,
  TouchKind,
} from "./types";

export interface KindOption {
  kind: TouchKind;
  label: string;
}

/** What we did — the quick log's first group, in the order it lists them. */
export const OUR_KINDS: readonly KindOption[] = [
  { kind: "comment_post", label: "Commented on a post" },
  { kind: "same_thread", label: "Commented in the same thread" },
  { kind: "like", label: "Liked / reposted" },
  { kind: "comment_company_post", label: "Commented on a company post" },
  { kind: "email", label: "Email" },
  { kind: "met", label: "Met in person" },
  { kind: "connect_sent", label: "Sent connection request" },
  { kind: "message", label: "Sent a message" },
  { kind: "offer", label: "Sent an offer" },
];

/** What they did — the quick log's second group. */
export const THEIR_KINDS: readonly KindOption[] = [
  { kind: "reacted", label: "Reacted to our comment" },
  { kind: "engaged", label: "Engaged with us" },
  { kind: "connect_accepted", label: "Accepted the connection" },
  { kind: "replied", label: "Replied" },
  { kind: "meeting", label: "Booked a meeting" },
  { kind: "commercial_reply", label: "Asked for pricing / proposal" },
];

/** The guest track — our podcast and our media: the quick log's third group. */
export const GUEST_KINDS: readonly KindOption[] = [
  { kind: "podcast_invite", label: "Invited to the podcast" },
  { kind: "podcast_accepted", label: "Agreed to the podcast" },
  { kind: "podcast_recorded", label: "Podcast recorded" },
  { kind: "media_invite", label: "Invited to our media" },
  { kind: "media_accepted", label: "Agreed to our media piece" },
  { kind: "media_published", label: "Media piece published" },
];

/** Theirs among the guest kinds: they agreed. */
const GUEST_THEIRS = new Set<TouchKind>(["podcast_accepted", "media_accepted"]);

export interface KindGroup {
  title: string;
  options: readonly KindOption[];
}

export const KIND_GROUPS: readonly KindGroup[] = [
  { title: "We did", options: OUR_KINDS },
  { title: "They did", options: THEIR_KINDS },
  { title: "Guest", options: GUEST_KINDS },
];

/** The quick log's options flattened in on-screen order: the order arrow keys walk. */
export const QUICK_LOG_ORDER: readonly KindOption[] = [...OUR_KINDS, ...THEIR_KINDS, ...GUEST_KINDS];

const KIND_LABEL = new Map<TouchKind, string>(QUICK_LOG_ORDER.map((o) => [o.kind, o.label]));

export function kindLabel(kind: TouchKind | string): string {
  return KIND_LABEL.get(kind as TouchKind) ?? kind;
}

/** theirs is true for the kinds the other side does. `met` is both sides; it
 *  sits with ours in the quick log and is drawn as ours. */
export function isTheirs(kind: TouchKind): boolean {
  return THEIR_KINDS.some((o) => o.kind === kind) || GUEST_THEIRS.has(kind);
}

/** The quick-log arrow keys: the next index in on-screen order, wrapping. */
export function stepIndex(index: number, delta: number, length = QUICK_LOG_ORDER.length): number {
  if (length <= 0) {
    return 0;
  }
  return (((index + delta) % length) + length) % length;
}

export const PERSON_STAGES: readonly PersonStage[] = [
  "cold",
  "warming",
  "ready",
  "invited",
  "connected",
  "guest",
  "pitched",
  "replied",
  "commercial",
];

export const COMPANY_STAGES: readonly CompanyStage[] = [
  "research",
  "warming",
  "connected",
  "conversation",
  "commercial",
  "pipedrive",
  "parked",
];

const STAGE_LABEL: Record<string, string> = {
  cold: "Cold",
  warming: "Warming",
  ready: "Ready",
  invited: "Invited",
  connected: "Connected",
  guest: "Guest",
  pitched: "Pitched",
  replied: "Replied",
  commercial: "Commercial",
  research: "Not started",
  conversation: "Conversation",
  pipedrive: "Pipedrive",
  parked: "Parked",
};

export function stageLabel(stage: PersonStage | CompanyStage): string {
  return STAGE_LABEL[stage] ?? stage;
}

export const SEGMENTS: readonly Segment[] = ["dream100", "integrator", "foundation", "industry", "science", "other"];

const SEGMENT_LABEL: Record<Segment, string> = {
  dream100: "Dream 100",
  integrator: "Integrator",
  foundation: "Foundation",
  industry: "Industry",
  science: "Science",
  other: "Other",
};

export function segmentLabel(segment: Segment | string | undefined): string {
  return segment ? (SEGMENT_LABEL[segment as Segment] ?? segment) : "";
}

export const ROLES: readonly Role[] = [
  "champion",
  "decision_maker",
  "technical",
  "influencer",
  "user",
  "other",
];

const ROLE_LABEL: Record<Role, string> = {
  champion: "Champion",
  decision_maker: "Decision maker",
  technical: "Technical",
  influencer: "Influencer",
  user: "User",
  other: "Other",
};

export function roleLabel(role: Role | string | undefined): string {
  return role ? (ROLE_LABEL[role as Role] ?? role) : "";
}

export const SIGNAL_CATEGORIES: readonly SignalCategory[] = [
  "news",
  "funding",
  "hiring",
  "leadership",
  "product",
  "partnership",
  "event",
  "post",
  "appearance",
  "other",
];

const CATEGORY_LABEL: Record<SignalCategory, string> = {
  news: "News",
  funding: "Funding",
  hiring: "Hiring",
  leadership: "Leadership",
  product: "Product",
  partnership: "Partnership",
  event: "Event",
  post: "Post",
  appearance: "Appearance",
  other: "Other",
};

export function categoryLabel(category: SignalCategory | string): string {
  return CATEGORY_LABEL[category as SignalCategory] ?? category;
}

export const APPEARANCE_FORMATS: readonly string[] = [
  "talk",
  "podcast",
  "article",
  "webinar",
  "interview",
  "video",
];

// ---- attention: what wants doing, as the server lists it ----

/** The codes from most to least urgent, used to rank one entity against
 *  another (each entity's own list already comes most urgent first). */
export const ATTENTION_ORDER: readonly Attention[] = ["push", "write", "connect", "invite_guest", "news", "research", "quiet"];

export const PERSON_ATTENTION: readonly Attention[] = ["push", "write", "connect", "invite_guest", "quiet"];
export const COMPANY_ATTENTION: readonly Attention[] = ["push", "news", "research", "quiet"];

const PERSON_ATTENTION_LABEL: Record<string, string> = {
  push: "push to Pipedrive",
  write: "reason to write",
  connect: "ready to connect",
  invite_guest: "invite as a guest",
  quiet: "gone quiet",
};

const COMPANY_ATTENTION_LABEL: Record<string, string> = {
  push: "push to Pipedrive",
  news: "news to act on",
  research: "research due",
  quiet: "gone quiet",
};

export function attentionLabel(code: Attention | string, of: "person" | "company" = "person"): string {
  return (of === "company" ? COMPANY_ATTENTION_LABEL : PERSON_ATTENTION_LABEL)[code] ?? code;
}

/** attentionRank: the position of an entity's most urgent code; no attention ranks last. */
export function attentionRank(list: readonly Attention[] | undefined): number {
  const first = list?.[0];
  const i = first ? ATTENTION_ORDER.indexOf(first) : -1;
  return i < 0 ? ATTENTION_ORDER.length : i;
}
