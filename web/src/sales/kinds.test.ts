import { describe, expect, it } from "vitest";

import {
  COMPANY_STAGES,
  KIND_GROUPS,
  OUR_KINDS,
  PERSON_STAGES,
  QUICK_LOG_ORDER,
  THEIR_KINDS,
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
];

// The quick log is the most used control: two groups, ours first, every kind
// of the wire contract exactly once, in the order the arrow keys walk.
describe("the quick log's kind groups", () => {
  it("lists what we did, then what they did", () => {
    expect(KIND_GROUPS.map((g) => g.title)).toEqual(["We did", "They did"]);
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
  it("orders a person's stages cold to commercial — the stepper's eight steps", () => {
    expect(PERSON_STAGES).toEqual([
      "cold",
      "warming",
      "ready",
      "invited",
      "connected",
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
