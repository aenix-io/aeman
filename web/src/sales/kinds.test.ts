import { describe, expect, it } from "vitest";

import {
  COMPANY_STAGES,
  KIND_GROUPS,
  OUR_KINDS,
  PERSON_STAGES,
  QUICK_LOG_ORDER,
  THEIR_KINDS,
  GUEST_KINDS,
  attentionLabel,
  attentionRank,
  isTheirs,
  kindLabel,
  stageLabel,
  stepIndex,
} from "./kinds";
import type { TouchKind } from "./types";

const ALL_KINDS: TouchKind[] = [
  "comment_post",
  "same_thread",
  "comment_company_post",
  "like",
  "email",
  "met",
  "reacted",
  "engaged",
  "connect_sent",
  "connect_accepted",
  "message",
  "offer",
  "replied",
  "meeting",
  "commercial_reply",
  "podcast_invite",
  "podcast_accepted",
  "podcast_recorded",
  "media_invite",
  "media_accepted",
  "media_published",
];

// The quick log is the most used control: three groups, ours first, every kind
// of the wire contract exactly once, in the order the arrow keys walk.
describe("the quick log's kind groups", () => {
  it("lists what we did, what they did, then the guest track", () => {
    expect(KIND_GROUPS.map((g) => g.title)).toEqual(["We did", "They did", "Guest"]);
    expect(GUEST_KINDS.map((o) => o.kind)).toEqual([
      "podcast_invite",
      "podcast_accepted",
      "podcast_recorded",
      "media_invite",
      "media_accepted",
      "media_published",
    ]);
    expect(OUR_KINDS.map((o) => o.kind)).toEqual([
      "comment_post",
      "same_thread",
      "like",
      "comment_company_post",
      "email",
      "met",
      "connect_sent",
      "message",
      "offer",
    ]);
    expect(THEIR_KINDS.map((o) => o.kind)).toEqual([
      "reacted",
      "engaged",
      "connect_accepted",
      "replied",
      "meeting",
      "commercial_reply",
    ]);
  });

  it("offers every touch kind exactly once", () => {
    const kinds = QUICK_LOG_ORDER.map((o) => o.kind);
    expect(new Set(kinds).size).toBe(kinds.length);
    expect([...kinds].sort()).toEqual([...ALL_KINDS].sort());
  });

  it("puts 'met' with ours: it is both sides, and we are the ones logging it", () => {
    expect(isTheirs("met")).toBe(false);
    expect(isTheirs("replied")).toBe(true);
    expect(isTheirs("offer")).toBe(false);
    expect(isTheirs("podcast_accepted")).toBe(true);
    expect(isTheirs("podcast_invite")).toBe(false);
  });

  it("labels kinds in plain words and passes an unknown kind through", () => {
    expect(kindLabel("connect_sent")).toBe("Sent connection request");
    expect(kindLabel("commercial_reply")).toBe("Asked for pricing / proposal");
    expect(kindLabel("future_kind")).toBe("future_kind");
  });
});

describe("stepIndex (arrow keys)", () => {
  it("moves by one and wraps at both ends", () => {
    expect(stepIndex(0, 1)).toBe(1);
    expect(stepIndex(QUICK_LOG_ORDER.length - 1, 1)).toBe(0);
    expect(stepIndex(0, -1)).toBe(QUICK_LOG_ORDER.length - 1);
  });

  it("stays at zero over an empty list", () => {
    expect(stepIndex(3, 1, 0)).toBe(0);
  });
});

describe("stages", () => {
  it("orders a person's stages cold to commercial — the stepper's nine steps, guest after connected", () => {
    expect(PERSON_STAGES).toEqual([
      "cold",
      "warming",
      "ready",
      "invited",
      "connected",
      "guest",
      "pitched",
      "replied",
      "commercial",
    ]);
  });

  it("names every person and company stage in words", () => {
    for (const s of [...PERSON_STAGES, ...COMPANY_STAGES]) {
      expect(stageLabel(s)).toMatch(/^[A-Z]/);
    }
  });
});

describe("attention", () => {
  it("names each code in words, per side", () => {
    expect(attentionLabel("news", "company")).toBe("news to act on");
    expect(attentionLabel("research", "company")).toBe("research due");
    expect(attentionLabel("invite_guest")).toBe("invite as a guest");
    expect(attentionLabel("push")).toBe("push to Pipedrive");
  });

  it("ranks by the most urgent code; none ranks last", () => {
    expect(attentionRank(["push", "quiet"])).toBeLessThan(attentionRank(["news"]));
    expect(attentionRank(["quiet"])).toBeLessThan(attentionRank([]));
    expect(attentionRank(undefined)).toBe(attentionRank([]));
  });
});
