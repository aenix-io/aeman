import { describe, expect, it } from "vitest";
import { lastSubtaskOf, subtaskShows } from "./subtasks";

const base = { team: "portal", parent: "p1" };

describe("subtaskShows", () => {
  it("shows a subtask of the day's own sprint", () => {
    expect(subtaskShows({ ...base, sprintStart: "2026-08-26" },
      { today: "2026-08-26", day: "2026-08-26" })).toBe(true);
  });

  it("hides one deferred to a later day until that day arrives", () => {
    const c = { ...base, startDate: "2026-08-28", sprintStart: "2026-08-26" };
    expect(subtaskShows(c, { today: "2026-08-26", day: "2026-08-26" })).toBe(false);
    expect(subtaskShows(c, { today: "2026-08-26", day: "2026-08-28" })).toBe(true);
  });

  // The bug: a subtask FINISHED in an earlier sprint stays in that sprint by
  // design, while its parent carries on. Hiding it left the parent with no
  // children and no expand arrow — on a progress bar derived from exactly
  // those children. The person who inherited the card saw 90% and no way to
  // learn why.
  it("shows a subtask left behind in an earlier sprint — the parent's bar is made of it", () => {
    expect(subtaskShows({ ...base, sprintStart: "2026-08-25", progress: 100 },
      { today: "2026-08-26", day: "2026-08-26" })).toBe(true);
  });

  it("shows an OPEN subtask left behind too — it is still the group's work", () => {
    expect(subtaskShows({ ...base, sprintStart: "2026-08-25", progress: 40 },
      { today: "2026-08-26", day: "2026-08-26" })).toBe(true);
  });

  // Rolling the board back to an earlier day keeps the old behaviour: a
  // subtask that had not joined a sprint yet does not appear before its time.
  it("hides a subtask whose sprint had not started on the viewed day", () => {
    expect(subtaskShows({ ...base, sprintStart: "2026-08-26" },
      { today: "2026-08-26", day: "2026-08-25" })).toBe(false);
  });

  it("shows one with no sprint of its own", () => {
    expect(subtaskShows({ ...base }, { today: "2026-08-26", day: "2026-08-26" })).toBe(true);
  });
});

// A card dropped on a FOLDED parent goes in as its last subtask (S22): the
// parent's subtasks are not drawn, so there is no place among them to aim
// at, and the end is what "into it" says. Subtasks are drawn in the board's
// order, so the card is moved right after the last one it will have.
describe("lastSubtaskOf", () => {
  const cards = [
    { itemId: "a1", parent: "A" },
    { itemId: "x", parent: undefined },
    { itemId: "a2", parent: "A" },
    { itemId: "b1", parent: "B" },
  ];

  it("is the parent's last subtask in the board's order", () => {
    expect(lastSubtaskOf(cards, "A", "x")).toBe("a2");
  });

  it("is not the card being moved itself", () => {
    expect(lastSubtaskOf(cards, "A", "a2")).toBe("a1");
  });

  it("is nothing for a parent with no other subtask: the card is its first", () => {
    expect(lastSubtaskOf(cards, "C", "x")).toBeNull();
    expect(lastSubtaskOf(cards, "B", "b1")).toBeNull();
  });
});
