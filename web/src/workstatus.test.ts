import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

import { describe, expect, it } from "vitest";
import { statusOf } from "./strategy";
import { HIDE_DONE, planStatuses, STATUS_FILTERS, STATUS_LABELS, statusSet, taskStatuses, workStatus } from "./workstatus";

// The Strategy board's Status filter reads one work status per task, mirroring
// board.WorkStatus: done when complete; else backlog when parked or placed
// nowhere; else in progress — in hand by a date or a sprint, review, locked
// and refused included, since somebody holds them.
describe("a task's work status", () => {
  const today = "2026-11-08";
  it.each([
    ["finished", { progress: 100, startDate: today, sprintStart: today }, "done"],
    ["finished by its stage", { stage: "done" as const, parked: true }, "done"],
    ["parked", { parked: true }, "backlog"],
    ["placed nowhere", {}, "backlog"],
    ["dated", { startDate: today, day: today }, "in-progress"],
    ["in a sprint", { sprintStart: today }, "in-progress"],
    ["an end date alone", { day: today }, "in-progress"],
    ["on review", { stage: "review" as const, progress: 50, sprintStart: today }, "in-progress"],
    ["locked", { stage: "locked" as const, progress: 50, sprintStart: today }, "in-progress"],
    ["refused", { stage: "refuse" as const, sprintStart: today }, "in-progress"],
    // The filter follows PLACEMENT: parked is the backlog whatever the card
    // still carries — dates, a stage.
    ["parked with dates", { parked: true, startDate: today, day: today, sprintStart: today }, "backlog"],
    ["parked on review", { stage: "review" as const, progress: 50, parked: true }, "backlog"],
    ["parked and locked", { stage: "locked" as const, progress: 50, parked: true }, "backlog"],
    ["on review, placed nowhere", { stage: "review" as const, progress: 50 }, "backlog"],
    // Complete is the board's: a recurrent card at 100 is finished; a stage
    // that holds a card (review, locked) keeps it open at 100.
    ["recurrent at 100", { stage: "recurrent" as const, progress: 100, sprintStart: today }, "done"],
    ["on review at 100", { stage: "review" as const, progress: 100, sprintStart: today }, "in-progress"],
    ["locked at 100", { stage: "locked" as const, progress: 100, sprintStart: today }, "in-progress"],
  ])("%s", (_name, card, want) => {
    expect(workStatus(card)).toBe(want);
  });
});

// The Strategy board row's BADGE may name the stage a card is held in (review,
// locked, refused) where the filter reads placement; on everything else the
// badge and the filter say the same thing. A held card's filter status is
// its placement's: a parked card on review is in the backlog, badge "Review".
describe("the row badge against the filter", () => {
  const today = "2026-11-08";
  const cards = [
    { progress: 100 },
    { stage: "done" as const, parked: true },
    { parked: true },
    {},
    { startDate: today },
    { day: today },
    { sprintStart: today },
    { parked: true, startDate: today, sprintStart: today },
    { stage: "review" as const, progress: 50, sprintStart: today },
    { stage: "review" as const, progress: 50, parked: true },
    { stage: "review" as const, progress: 50 },
    { stage: "locked" as const, progress: 100, sprintStart: today },
    { stage: "refuse" as const, parked: true },
    { stage: "recurrent" as const, progress: 100 },
  ];
  it.each(cards.map((c) => [JSON.stringify(c), c] as const))("%s", (_name, c) => {
    const badge = statusOf({ type: undefined, hierarchy: undefined, stage: undefined, progress: 0, ...c });
    if (badge === "review" || badge === "locked" || badge === "refused") {
      expect(workStatus(c)).not.toBe("done");
    } else {
      expect(badge).toBe(workStatus(c));
    }
  });
  it("keeps the stage on a parked card's badge", () => {
    expect(statusOf({ type: undefined, hierarchy: undefined, stage: "review", progress: 50, parked: true })).toBe("review");
    expect(workStatus({ stage: "review", progress: 50, parked: true })).toBe("backlog");
  });
});

// The filter offers five values: the three work statuses, Locked (a
// dependency holds the card, status.locked) and No items (a plan item with
// nothing under it) — in the toolbar's order, Done last.
describe("the status filter's values", () => {
  it("are offered in order, each with its label", () => {
    expect(STATUS_FILTERS).toEqual(["in-progress", "backlog", "locked", "no-items", "done"]);
    expect(STATUS_FILTERS.map((s) => STATUS_LABELS[s])).toEqual(["In progress", "Backlog", "Locked", "No items", "Done"]);
  });
});

// "Hide done" is the owner's one-click ask: everything but done. A plan item
// with no tasks and a card waiting on a dependency are not done, so it keeps
// them — it used to be In progress and Backlog only, which an empty epic
// never matches.
describe("Hide done", () => {
  it("is every status but done", () => {
    expect([...HIDE_DONE].sort()).toEqual(["backlog", "in-progress", "locked", "no-items"]);
    expect(HIDE_DONE).not.toContain("done");
  });
});

describe("the selector's status set", () => {
  it("is sorted and comma-joined, unknown values dropped", () => {
    expect(statusSet(["in-progress", "backlog"])).toBe("backlog,in-progress");
    expect(statusSet(["done", "nonsense"])).toBe("done");
    expect(statusSet([...HIDE_DONE])).toBe("backlog,in-progress,locked,no-items");
    expect(statusSet(["no items", "blocked"])).toBe("");
    expect(statusSet([])).toBe("");
  });
});

// The server's own table (pkg/board, TestTheWorkStatusMatchesTheSharedFixture)
// is the contract: this copy answers every case of it the same way.
describe("the shared work-status fixture", () => {
  type Fixture = {
    cases: {
      name: string;
      card: { stage?: string; progress?: number; parked?: boolean; start?: string; day?: string; sprint?: string; locked?: boolean };
      status: string;
      matches?: string[];
    }[];
    plans: {
      name: string;
      hierarchy: "no-items" | "backlog" | "in-progress" | "done";
      locked?: boolean;
      byMarks?: boolean;
      matches: string[];
    }[];
  };
  const fixture = JSON.parse(
    readFileSync(fileURLToPath(new URL("../../pkg/board/testdata/work_status.json", import.meta.url)), "utf8"),
  ) as Fixture;
  it.each(fixture.cases.map((c) => [c.name, c] as const))("%s", (_name, c) => {
    const { stage, progress, parked, start, day, sprint } = c.card;
    expect(
      workStatus({
        stage: stage as Parameters<typeof workStatus>[0]["stage"],
        progress,
        parked,
        startDate: start,
        day,
        sprintStart: sprint,
      }),
    ).toBe(c.status);
  });
  // Every value a task answers: its work status, and locked while a
  // dependency holds it and it is not done. Hide done keeps it exactly when
  // it is not done.
  it.each(fixture.cases.map((c) => [c.name, c] as const))("%s: the filter values", (_name, c) => {
    const { stage, progress, parked, start, day, sprint, locked } = c.card;
    const got = taskStatuses(
      { stage: stage as Parameters<typeof workStatus>[0]["stage"], progress, parked, startDate: start, day, sprintStart: sprint },
      !!locked,
    );
    expect([...got].sort()).toEqual([...(c.matches ?? [c.status])].sort());
    expect(got.some((s) => HIDE_DONE.includes(s))).toBe(c.status !== "done");
  });
  // What a plan item answers by itself: no-items, locked — never when done.
  it.each(fixture.plans.map((p) => [p.name, p] as const))("plan %s", (_name, p) => {
    const got = planStatuses(p.hierarchy, !!p.locked, !!p.byMarks);
    expect([...got].sort()).toEqual([...p.matches].sort());
    if (p.hierarchy === "done") {
      expect(got.some((s) => HIDE_DONE.includes(s))).toBe(false);
    }
    if (p.hierarchy === "no-items") {
      expect(got.some((s) => HIDE_DONE.includes(s))).toBe(true);
    }
  });
});
