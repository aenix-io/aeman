import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  aimAt,
  applySlot,
  resolveDrop,
  trackPointer,
  RELEASE_WAIT,
  DRAG_SLOP,
  INTO_LINE,
  INTO_SLACK,
  type Aim,
  type DropContext,
  type GroupBox,
  type Ghost,
  boxesWithoutGhost,
  pointerInBase,
} from "./dragdrop";

// The Me and Team boards' drag (S22). Nothing in the list moves while a card
// is dragged: the rows are measured once (again on a scroll or a redraw),
// the target is read off those boxes, and where the card would land is a
// mark drawn over them. These cases are the contract of that reading.

const ROW = 40;
const GAP = 4;

/** A group of rows stacked from `top`, ROW tall and GAP apart, at `left`. */
const group = (key: string, ids: string[], top = 0, left = 0, width = 200): GroupBox => {
  const rows = ids.map((id, i) => {
    const t = top + 4 + i * (ROW + GAP);
    return { id, top: t, bottom: t + ROW, left, right: left + width };
  });
  const bottom = rows.length ? rows[rows.length - 1].bottom + 40 : top + 60;
  return { key, top, bottom, left, right: left + width, rows };
};

const rowAt = (g: GroupBox, id: string) => g.rows.find((r) => r.id === id)!;
/** The y at `fraction` of a row's height. */
const yIn = (g: GroupBox, id: string, fraction: number) => {
  const r = rowAt(g, id);
  return r.top + (r.bottom - r.top) * fraction;
};
const always = () => true;
const never = () => false;

describe("aiming a drag on the Me and Team boards", () => {
  const g = group("z", ["a", "b", "c"]);

  // A card goes UNDER another by being held over that card's RIGHT part —
  // the old Todoist-like reach to the right — and next to it over its left
  // part, before or after by the row's halves.
  const right = (f: number) => g.left + (g.right - g.left) * f;

  it("reads a row's right part as into it, whatever the height", () => {
    for (const fy of [0.05, 0.5, 0.95]) {
      expect(aimAt([g], right(0.8), yIn(g, "b", fy), null, always)).toEqual({ group: "z", row: "b", zone: "into" });
    }
  });

  it("reads a row's left part by its halves: the top half before it, the bottom half after it", () => {
    expect(aimAt([g], right(0.3), yIn(g, "b", 0.45), null, always)).toEqual({ group: "z", row: "b", zone: "before" });
    expect(aimAt([g], right(0.3), yIn(g, "b", 0.55), null, always)).toEqual({ group: "z", row: "b", zone: "after" });
  });

  it("puts the line between the two at the middle of the row's width: the left half places, the right half nests", () => {
    expect(INTO_LINE).toBe(0.5);
    expect(aimAt([g], right(0.49), yIn(g, "b", 0.2), null, always)?.zone).toBe("before");
    expect(aimAt([g], right(0.51), yIn(g, "b", 0.2), null, always)?.zone).toBe("into");
    expect(aimAt([g], right(0.5), yIn(g, "b", 0.8), null, always)?.zone).toBe("into");
  });

  it("has no right part on a row that takes nothing under it: halves across the whole width", () => {
    expect(aimAt([g], right(0.9), yIn(g, "b", 0.45), null, never)?.zone).toBe("before");
    expect(aimAt([g], right(0.9), yIn(g, "b", 0.55), null, never)?.zone).toBe("after");
  });

  it("holds into until the pointer is well left of the line, and next-to until it is well right of it", () => {
    const into: Aim = { group: "z", row: "b", zone: "into" };
    const before: Aim = { group: "z", row: "b", zone: "before" };
    const near = right(INTO_LINE - INTO_SLACK / 2);
    const far = right(INTO_LINE + INTO_SLACK / 2);
    expect(aimAt([g], near, yIn(g, "b", 0.2), into, always)?.zone).toBe("into");
    expect(aimAt([g], right(INTO_LINE - INTO_SLACK * 1.5), yIn(g, "b", 0.2), into, always)?.zone).toBe("before");
    expect(aimAt([g], far, yIn(g, "b", 0.2), before, always)?.zone).toBe("before");
    expect(aimAt([g], right(INTO_LINE + INTO_SLACK * 1.5), yIn(g, "b", 0.2), before, always)?.zone).toBe("into");
  });

  it("holds the half it stood on until the pointer is well past the middle — a wobble keeps it", () => {
    const before: Aim = { group: "z", row: "b", zone: "before" };
    expect(aimAt([g], 10, yIn(g, "b", 0.55), null, never)?.zone).toBe("after");
    expect(aimAt([g], 10, yIn(g, "b", 0.55), before, never)?.zone).toBe("before");
    expect(aimAt([g], 10, yIn(g, "b", 0.55), before, always)?.zone).toBe("before");
  });

  it("keeps the row it stood on a little past that row's edge", () => {
    const after: Aim = { group: "z", row: "a", zone: "after" };
    // Fresh, the gap below a row reads as the next row; held, it is still
    // the end of the row the aim stood on.
    const y = rowAt(g, "a").bottom + 3;
    expect(aimAt([g], 10, y, null, always)).toEqual({ group: "z", row: "b", zone: "before" });
    expect(aimAt([g], 10, y, after, always)).toEqual(after);
  });

  it("reads the gap between two rows as before the lower one", () => {
    const y = rowAt(g, "a").bottom + GAP / 2;
    expect(aimAt([g], 10, y, null, always)).toEqual({ group: "z", row: "b", zone: "before" });
  });

  it("reads the space below the last row, and an empty group, as the end of the group", () => {
    expect(aimAt([g], 10, rowAt(g, "c").bottom + 20, null, always)).toEqual({ group: "z", row: null, zone: "end" });
    const empty = group("e", [], 500);
    expect(aimAt([empty], 10, 530, null, always)).toEqual({ group: "e", row: null, zone: "end" });
  });

  it("reads the group under the pointer — a Team column beside another — and nothing off every group", () => {
    const alice = group("alice", ["a"], 0, 0);
    const bob = group("bob", ["b"], 0, 220);
    expect(aimAt([alice, bob], 230, yIn(bob, "b", 0.1), null, always)).toEqual({ group: "bob", row: "b", zone: "before" });
    expect(aimAt([alice, bob], 210, 10, null, always)).toBeNull();
    expect(aimAt([alice, bob], 10, 5000, null, always)).toBeNull();
  });
});

describe("what a drop on the Me and Team boards does", () => {
  // Group z: A with its subtasks a1 a2 unfolded, then B, then C.
  const parents: Record<string, string> = { a1: "A", a2: "A" };
  const ctx = (active: string, over: Partial<DropContext> = {}): DropContext => ({
    groups: [
      { key: "z", ids: ["A", "a1", "a2", "B", "C"] },
      { key: "y", ids: ["D"] },
    ],
    active,
    parentOf: (id) => parents[id],
    canNest: always,
    canEnter: always,
    ...over,
  });
  const aim = (row: string | null, zone: Aim["zone"], g = "z"): Aim => ({ group: g, row, zone });

  it("puts a card before or after a top-level row at that place, top-level", () => {
    expect(resolveDrop(aim("C", "before"), ctx("B"))).toBeNull(); // its own place
    expect(resolveDrop(aim("C", "after"), ctx("B"))).toMatchObject({ kind: "slot", group: "z", index: 4, under: null });
    expect(resolveDrop(aim("A", "before"), ctx("C"))).toMatchObject({ kind: "slot", group: "z", index: 0, under: null });
  });

  it("is no drop at all where the card already stands", () => {
    expect(resolveDrop(aim("B", "before"), ctx("B"))).toBeNull();
    expect(resolveDrop(aim("B", "after"), ctx("B"))).toBeNull();
    expect(resolveDrop(aim("a2", "after"), ctx("a2"))).toBeNull();
  });

  it("makes a card dropped before or after a subtask a sibling under the same parent", () => {
    expect(resolveDrop(aim("a2", "before"), ctx("C"))).toMatchObject({ kind: "slot", index: 2, under: "A" });
    expect(resolveDrop(aim("a2", "after"), ctx("C"))).toMatchObject({ kind: "slot", index: 3, under: "A" });
    // A subtask reordered among its siblings stays one.
    expect(resolveDrop(aim("a1", "before"), ctx("a2"))).toMatchObject({ kind: "slot", index: 1, under: "A" });
  });

  it("takes a subtask out of its parent when it is dropped before or after a top-level row — no gesture to the left", () => {
    expect(resolveDrop(aim("C", "after"), ctx("a1"))).toMatchObject({ kind: "slot", index: 4, under: null });
    expect(resolveDrop(aim("A", "before"), ctx("a2"))).toMatchObject({ kind: "slot", index: 0, under: null });
    // Right below its block, before the next top-level card.
    expect(resolveDrop(aim("B", "before"), ctx("a1"))).toMatchObject({ kind: "slot", index: 2, under: null });
  });

  it("reads the place right after an unfolded parent as its first subtask", () => {
    expect(resolveDrop(aim("A", "after"), ctx("C"))).toMatchObject({ kind: "slot", index: 1, under: "A" });
    // The first subtask aimed just below its own parent stays where it is.
    expect(resolveDrop(aim("A", "after"), ctx("a1"))).toBeNull();
  });

  it("re-parents a subtask dropped into another card, in one gesture", () => {
    expect(resolveDrop(aim("B", "into"), ctx("a1"))).toEqual({ kind: "into", group: "z", parent: "B" });
    expect(resolveDrop(aim("D", "into", "y"), ctx("a2"))).toEqual({ kind: "into", group: "y", parent: "D" });
  });

  it("is no drop into the card's own parent, nor into itself", () => {
    expect(resolveDrop(aim("A", "into"), ctx("a1"))).toBeNull();
    expect(resolveDrop(aim("B", "into"), ctx("B"))).toBeNull();
  });

  it("offers no subtask place to a card that may not sit under that parent", () => {
    // A card with subtasks of its own, say: one level deep only.
    const refuse = ctx("C", { canNest: (p) => p !== "A" });
    expect(resolveDrop(aim("a1", "after"), refuse)).toBeNull();
    expect(resolveDrop(aim("A", "after"), refuse)).toBeNull();
    // Its own parent is no question of may: a subtask always stays among its siblings.
    expect(resolveDrop(aim("a1", "before"), ctx("a2", { canNest: never }))).toMatchObject({ under: "A" });
  });

  it("asks the board before a card crosses into another group, but not before it nests under a parent there", () => {
    const zoneBound = ctx("B", { canEnter: (g) => g === "z" });
    expect(resolveDrop(aim("D", "before", "y"), zoneBound)).toBeNull();
    expect(resolveDrop(aim(null, "end", "y"), zoneBound)).toBeNull();
    expect(resolveDrop(aim("C", "after"), zoneBound)).toMatchObject({ kind: "slot", group: "z" });
    // Nesting is the board's canNest (its grouping rule), asked on its own.
    const parentsInY: Record<string, string> = { ...parents, d1: "D" };
    const crossing: DropContext = {
      ...zoneBound,
      groups: [
        { key: "z", ids: ["A", "a1", "a2", "B", "C"] },
        { key: "y", ids: ["D", "d1"] },
      ],
      parentOf: (id) => parentsInY[id],
    };
    expect(resolveDrop(aim("d1", "before", "y"), crossing)).toMatchObject({ kind: "slot", group: "y", under: "D" });
  });

  it("is no target on the card's own subtasks", () => {
    expect(resolveDrop(aim("a1", "before"), ctx("A"))).toBeNull();
    expect(resolveDrop(aim("a2", "into"), ctx("A"))).toBeNull();
  });

  it("drops at the end of a group as a top-level card, even below a parent's last subtask", () => {
    const tail: DropContext = { ...ctx("B"), groups: [{ key: "z", ids: ["B", "A", "a1"] }] };
    expect(resolveDrop(aim(null, "end"), tail)).toMatchObject({ kind: "slot", index: 2, under: null });
    expect(resolveDrop(aim(null, "end", "y"), ctx("B"))).toMatchObject({ kind: "slot", group: "y", index: 1, under: null });
  });

  it("is nothing without an aim", () => {
    expect(resolveDrop(null, ctx("B"))).toBeNull();
  });
});

describe("the order a slot drop leaves", () => {
  const groups = [
    { key: "z", ids: ["A", "B", "C"] },
    { key: "y", ids: ["D"] },
  ];

  it("moves the card within its group to the slot's place", () => {
    expect(applySlot(groups, "A", { group: "z", index: 2 })).toEqual([
      { key: "z", ids: ["B", "C", "A"] },
      { key: "y", ids: ["D"] },
    ]);
  });

  it("takes the card out of its group and into another", () => {
    expect(applySlot(groups, "B", { group: "y", index: 0 })).toEqual([
      { key: "z", ids: ["A", "C"] },
      { key: "y", ids: ["B", "D"] },
    ]);
  });
});

describe("a press on a card: a click or a drag", () => {
  const pointer = (type: string, x: number, y: number) => Object.assign(new Event(type, { cancelable: true }), { clientX: x, clientY: y });

  const handlers = () => ({
    start: vi.fn(),
    move: vi.fn(),
    drop: vi.fn(),
    cancel: vi.fn(),
    click: vi.fn(),
  });

  it("is a click while the pointer stays within the slop", () => {
    const target = new EventTarget();
    const h = handlers();
    trackPointer({ clientX: 0, clientY: 0 }, h, target);
    target.dispatchEvent(pointer("pointermove", DRAG_SLOP - 1, 0));
    target.dispatchEvent(pointer("pointerup", DRAG_SLOP - 1, 0));
    expect(h.click).toHaveBeenCalledOnce();
    expect(h.start).not.toHaveBeenCalled();
    expect(h.drop).not.toHaveBeenCalled();
  });

  it("starts a drag past the slop, follows the pointer and drops where it is let go", () => {
    const target = new EventTarget();
    const h = handlers();
    trackPointer({ clientX: 0, clientY: 0 }, h, target);
    target.dispatchEvent(pointer("pointermove", 0, DRAG_SLOP + 1));
    target.dispatchEvent(pointer("pointermove", 0, 30));
    target.dispatchEvent(pointer("pointerup", 0, 40));
    expect(h.start).toHaveBeenCalledWith({ x: 0, y: DRAG_SLOP + 1 });
    expect(h.move).toHaveBeenLastCalledWith({ x: 0, y: 30 });
    expect(h.drop).toHaveBeenCalledWith({ x: 0, y: 40 });
    expect(h.click).not.toHaveBeenCalled();
    // The press is over: nothing more reaches the handlers.
    target.dispatchEvent(pointer("pointermove", 0, 90));
    expect(h.move).toHaveBeenCalledTimes(1);
  });

  it("swallows the click the browser sends after a drag is let go", () => {
    const target = new EventTarget();
    trackPointer({ clientX: 0, clientY: 0 }, handlers(), target);
    target.dispatchEvent(pointer("pointermove", 0, 20));
    target.dispatchEvent(pointer("pointerup", 0, 20));
    const click = new Event("click", { cancelable: true });
    target.dispatchEvent(click);
    expect(click.defaultPrevented).toBe(true);
  });

  it("is cancelled by Escape and by a cancelled pointer, dropping nothing", () => {
    const target = new EventTarget();
    const h = handlers();
    trackPointer({ clientX: 0, clientY: 0 }, h, target);
    target.dispatchEvent(pointer("pointermove", 0, 20));
    target.dispatchEvent(Object.assign(new Event("keydown"), { key: "Escape" }));
    target.dispatchEvent(pointer("pointerup", 0, 20));
    expect(h.cancel).toHaveBeenCalledOnce();
    expect(h.drop).not.toHaveBeenCalled();

    const h2 = handlers();
    trackPointer({ clientX: 0, clientY: 0 }, h2, target);
    target.dispatchEvent(pointer("pointermove", 0, 20));
    target.dispatchEvent(pointer("pointercancel", 0, 20));
    expect(h2.cancel).toHaveBeenCalledOnce();
    expect(h2.drop).not.toHaveBeenCalled();
  });
});

// The landing card (S22): where a card would land is drawn as the card
// itself, outlined, in its place among the rows — and it pushes the rows
// below it down. The aim is read against the rows as they stand WITHOUT
// it, or the rows it pushed would read as another place, which would move
// it again: the target would flip back and forth under a still pointer.
describe("aiming past the landing card", () => {
  const g = group("z", ["a", "b", "c"], 0, 0, 200);
  const SHIFT = ROW + GAP;
  /** The landing card drawn at the top of `row` (pushing it down). */
  const landingBefore = (row: string): Ghost => {
    const top = rowAt(g, row).top;
    return { top, bottom: top + ROW, left: 0, right: 200, shift: SHIFT };
  };
  /** The rows as drawn with the landing card before `row`. */
  const drawn = (row: string): GroupBox => {
    const at = rowAt(g, row).top;
    const push = <T extends { top: number; bottom: number }>(b: T): T =>
      b.top >= at ? { ...b, top: b.top + SHIFT, bottom: b.bottom + SHIFT } : b;
    return { ...g, bottom: g.bottom + SHIFT, rows: g.rows.map(push) };
  };

  it("takes the pushed rows back to where they stood without it", () => {
    expect(boxesWithoutGhost([drawn("b")], landingBefore("b"))).toEqual([g]);
    expect(boxesWithoutGhost([drawn("b")], null)).toEqual([drawn("b")]);
  });

  it("moves only the column it stands in — a Team column beside is not pushed", () => {
    const beside = group("bob", ["x", "y"], 0, 220);
    expect(boxesWithoutGhost([drawn("b"), beside], landingBefore("b"))).toEqual([g, beside]);
  });

  it("reads a pointer below the landing card as that much higher, and one beside it as it is", () => {
    const ghost = landingBefore("b");
    expect(pointerInBase({ x: 10, y: ghost.top + SHIFT + 5 }, ghost)).toEqual({ x: 10, y: ghost.top + 5 });
    expect(pointerInBase({ x: 10, y: ghost.top - 5 }, ghost)).toEqual({ x: 10, y: ghost.top - 5 });
    expect(pointerInBase({ x: 300, y: ghost.top + SHIFT + 5 }, ghost)).toEqual({ x: 300, y: ghost.top + SHIFT + 5 });
    expect(pointerInBase({ x: 10, y: 500 }, null)).toEqual({ x: 10, y: 500 });
  });

  it("holds the aim while the pointer is over the landing card itself", () => {
    const ghost = landingBefore("b");
    expect(pointerInBase({ x: 10, y: ghost.top + 3 }, ghost)).toBeNull();
    expect(pointerInBase({ x: 10, y: ghost.top + SHIFT - 1 }, ghost)).toBeNull();
  });

  it("does not flip under a still pointer once the landing card has pushed the rows", () => {
    // Aimed at b's top part: the landing card goes in before b, and b is
    // pushed down under the pointer. Read against the drawn rows, the same
    // pointer would now be over a's place / the landing card; read through
    // pointerInBase against the rows without it, the aim stays.
    const y = yIn(g, "b", 0.1);
    const first = aimAt([g], 10, y, null, always);
    expect(first).toEqual({ group: "z", row: "b", zone: "before" });
    const ghost = landingBefore("b");
    for (const py of [y, y + 10, y + SHIFT, y + SHIFT + 2]) {
      const p = pointerInBase({ x: 10, y: py }, ghost);
      const next = p ? aimAt(boxesWithoutGhost([drawn("b")], ghost), p.x, p.y, first, always) : first;
      expect(next).toEqual(first);
    }
  });
});

// Into a parent: where among its subtasks the card lands is what the
// landing card shows. An UNFOLDED parent's subtasks are rows to aim at, so
// a drop lands at the exact place it was let go — its right part is the first
// place under it; a FOLDED parent shows none, so a drop on it is appended
// as its last subtask.
describe("a drop under a parent lands where it was let go", () => {
  const parents: Record<string, string> = { a1: "A", a2: "A" };
  const ctx = (active: string): DropContext => ({
    groups: [{ key: "z", ids: ["A", "a1", "a2", "B", "C"] }],
    active,
    parentOf: (id) => parents[id],
    canNest: always,
    canEnter: always,
  });
  const aim = (row: string, zone: Aim["zone"]): Aim => ({ group: "z", row, zone });

  it("is the first subtask on the right part of an unfolded parent", () => {
    expect(resolveDrop(aim("A", "into"), ctx("C"))).toEqual({ kind: "slot", group: "z", index: 1, under: "A", row: "A", edge: "bottom" });
  });

  it("is the place between two subtasks it was let go at", () => {
    expect(resolveDrop(aim("a2", "before"), ctx("C"))).toMatchObject({ kind: "slot", index: 2, under: "A" });
    expect(resolveDrop(aim("a1", "after"), ctx("C"))).toMatchObject({ kind: "slot", index: 2, under: "A" });
  });

  it("is after the last subtask when let go below it", () => {
    expect(resolveDrop(aim("a2", "after"), ctx("C"))).toMatchObject({ kind: "slot", index: 3, under: "A" });
  });

  it("is appended as the last subtask of a folded parent", () => {
    expect(resolveDrop(aim("B", "into"), ctx("C"))).toEqual({ kind: "into", group: "z", parent: "B" });
  });

  it("re-parents a subtask of another parent to the first place of an unfolded one", () => {
    const two: DropContext = {
      ...ctx("b1"),
      groups: [{ key: "z", ids: ["A", "a1", "B", "b1"] }],
      parentOf: (id) => ({ a1: "A", b1: "B" })[id],
    };
    expect(resolveDrop(aim("A", "into"), two)).toMatchObject({ kind: "slot", index: 1, under: "A" });
  });
});

// The card in hand is HIDDEN while it is dragged (as on the Backlog): its
// row is not drawn and not measured, and the rows close up over its place.
// Both sides of the gap it left — after the row above it, before the row
// below it — are its own place, and a drop there is no drop at all.
describe("a drag with the card in hand hidden", () => {
  // B is lifted: the rows as measured are A and C, closed up.
  const g = group("z", ["A", "C"]);
  const ctx: DropContext = {
    groups: [{ key: "z", ids: ["A", "B", "C"] }],
    active: "B",
    parentOf: () => undefined,
    canNest: always,
    canEnter: always,
  };
  const at = (row: string, fy: number) => resolveDrop(aimAt([g], 10, yIn(g, row, fy), null, never), ctx);

  it("is no drop right below the row above its place, nor right above the row below it", () => {
    expect(at("A", 0.9)).toBeNull();
    expect(at("C", 0.1)).toBeNull();
  });

  it("moves it anywhere else", () => {
    expect(at("A", 0.1)).toMatchObject({ kind: "slot", index: 0 });
    expect(at("C", 0.9)).toMatchObject({ kind: "slot", index: 2 });
  });
});

describe("a press whose button was let go where the page could not see it", () => {
  const pointer = (type: string, x: number, y: number, buttons?: number) =>
    Object.assign(new Event(type, { cancelable: true }), { clientX: x, clientY: y, buttons });

  const handlers = () => ({ start: vi.fn(), move: vi.fn(), drop: vi.fn(), cancel: vi.fn(), click: vi.fn() });
  beforeEach(() => void vi.useFakeTimers());
  afterEach(() => void vi.useRealTimers());

  // Recorded in Firefox on the live board (2026-12-25): the move with no
  // button held came 83 ms BEFORE the release it belongs to. Read as a lost
  // release, it cancelled the drag and the card went back.
  it("drops where it is let go when a move with no button held comes just before the release", () => {
    const target = new EventTarget();
    const h = handlers();
    trackPointer({ clientX: 226, clientY: 355 }, h, target);
    target.dispatchEvent(pointer("pointermove", 226, 359, 1));
    target.dispatchEvent(pointer("pointermove", 214, 842, 1));
    target.dispatchEvent(pointer("pointermove", 214, 841, 0));
    vi.advanceTimersByTime(83);
    target.dispatchEvent(pointer("pointerup", 214, 841, 0));
    vi.advanceTimersByTime(RELEASE_WAIT * 2);
    expect(h.drop).toHaveBeenCalledExactlyOnceWith({ x: 214, y: 841 });
    expect(h.cancel).not.toHaveBeenCalled();
  });

  it("cancels a drag whose release never comes, and does not follow the pointer meanwhile", () => {
    const target = new EventTarget();
    const h = handlers();
    trackPointer({ clientX: 0, clientY: 0 }, h, target);
    target.dispatchEvent(pointer("pointermove", 0, 20, 1));
    target.dispatchEvent(pointer("pointermove", 0, 40, 0));
    vi.advanceTimersByTime(RELEASE_WAIT / 2);
    target.dispatchEvent(pointer("pointermove", 0, 60, 0)); // does not start the wait anew
    expect(h.cancel).not.toHaveBeenCalled();
    vi.advanceTimersByTime(RELEASE_WAIT / 2);
    expect(h.cancel).toHaveBeenCalledOnce();
    target.dispatchEvent(pointer("pointerup", 0, 60, 0));
    expect(h.move).not.toHaveBeenCalled();
    expect(h.drop).not.toHaveBeenCalled();
  });

  it("cancels at once on the next press: the release of the last one was lost", () => {
    const target = new EventTarget();
    const h = handlers();
    trackPointer({ clientX: 0, clientY: 0 }, h, target);
    target.dispatchEvent(pointer("pointermove", 0, 20, 1));
    target.dispatchEvent(pointer("pointermove", 0, 40, 0));
    target.dispatchEvent(pointer("pointerdown", 0, 50, 1));
    target.dispatchEvent(pointer("pointerup", 0, 50, 0));
    expect(h.cancel).toHaveBeenCalledOnce();
    expect(h.drop).not.toHaveBeenCalled();
  });

  it("goes on with the drag when the button turns out to be held", () => {
    const target = new EventTarget();
    const h = handlers();
    trackPointer({ clientX: 0, clientY: 0 }, h, target);
    target.dispatchEvent(pointer("pointermove", 0, 20, 1));
    target.dispatchEvent(pointer("pointermove", 0, 30, 0));
    target.dispatchEvent(pointer("pointermove", 0, 40, 1));
    vi.advanceTimersByTime(RELEASE_WAIT * 2);
    expect(h.move).toHaveBeenLastCalledWith({ x: 0, y: 40 });
    expect(h.cancel).not.toHaveBeenCalled();
  });

  it("ends a press that never became a drag and whose release never comes, with no click", () => {
    const target = new EventTarget();
    const h = handlers();
    trackPointer({ clientX: 0, clientY: 0 }, h, target);
    target.dispatchEvent(pointer("pointermove", 0, 40, 0));
    vi.advanceTimersByTime(RELEASE_WAIT);
    target.dispatchEvent(pointer("pointerup", 0, 40, 0));
    for (const f of [h.start, h.click, h.cancel, h.drop]) {
      expect(f).not.toHaveBeenCalled();
    }
  });

  it("drops a flick whose only moves came with no button held: let go far from the press is no click", () => {
    const target = new EventTarget();
    const h = handlers();
    trackPointer({ clientX: 0, clientY: 0 }, h, target);
    target.dispatchEvent(pointer("pointermove", 0, 40, 0));
    target.dispatchEvent(pointer("pointerup", 0, 40, 0));
    expect(h.start).toHaveBeenCalledOnce();
    expect(h.drop).toHaveBeenCalledExactlyOnceWith({ x: 0, y: 40 });
    expect(h.click).not.toHaveBeenCalled();
  });

  it("keeps the Escape that cancels a drag from anything else listening", () => {
    const target = new EventTarget();
    const h = { start: vi.fn(), move: vi.fn(), drop: vi.fn(), cancel: vi.fn() };
    trackPointer({ clientX: 0, clientY: 0 }, h, target);
    target.dispatchEvent(pointer("pointermove", 0, 20, 1));
    const esc = Object.assign(new Event("keydown", { cancelable: true }), { key: "Escape" });
    target.dispatchEvent(esc);
    expect(h.cancel).toHaveBeenCalledOnce();
    expect(esc.cancelBubble).toBe(true);
  });
});
