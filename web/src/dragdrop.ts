// The Me and Team boards' drag (S22), and the press-to-drag gesture every
// hand-rolled board drag shares (the Backlog's too).
//
// While a card is dragged it is taken out of the list (display: none; its
// place closes up, as on the Backlog), and the rest of the list moves only
// to make room for one thing: the LANDING CARD, the card in hand drawn
// outlined where it would come to rest. Nothing follows the pointer. The
// target is read off the rows as they stand without the card in hand and
// WITHOUT that landing card (boxesWithoutGhost, pointerInBase) — measured
// once the card in hand is gone, and again after a scroll or a redraw —
// never off a layout the drag drew. The previous drag reshuffled the list
// on every row the pointer crossed, and the card under the pointer kept
// sliding away from it — slow on a long board, and the shadow drifted.
//
// What a place means is the row it is next to (resolveDrop): before or
// after a top-level row is top-level, before or after a subtask is a
// sibling under the same parent, the RIGHT part of a row is INTO it (it becomes
// that card's subtask: the first one of an unfolded parent, the last of a
// folded one) — so a subtask leaves its parent by being put next to a
// top-level card, and moves to another parent by being dropped on it.

import { AIM_SLACK } from "./strategy";

/** How far the pointer must travel before a press on a card becomes a drag;
 *  a press that stays put is a click. */
export const DRAG_SLOP = 4;

/** How long a press waits for its release (ms) after a move that says no
 *  button is held. */
export const RELEASE_WAIT = 1000;

/** Where across a row its RIGHT part begins, as a fraction of its width:
 *  held there, the card goes UNDER that row — the reach to the right that
 *  has always meant "make it a subtask" on these boards. */
export const INTO_LINE = 0.5;

/** How far, as a fraction of a row's width, the pointer must go past
 *  INTO_LINE before an aim held on one side of it changes to the other. */
export const INTO_SLACK = 0.04;

export interface Box {
  top: number;
  bottom: number;
  left: number;
  right: number;
}

/** A row of a group as it was measured, in the viewport. */
export interface RowBox extends Box {
  id: string;
}

/** A group (a zone band, a Team cell) as measured, its rows top to bottom. */
export interface GroupBox extends Box {
  key: string;
  rows: RowBox[];
}

/** Where on the board the pointer stands: a row and the part of it —
 *  before, into, after — or the end of a group (below its last row, or an
 *  empty group). */
export interface Aim {
  group: string;
  row: string | null;
  zone: "before" | "into" | "after" | "end";
}

const inside = (b: Box, x: number, y: number) => x >= b.left && x < b.right && y >= b.top && y < b.bottom;

/** halfOf splits a row (its left part) in two: before its middle
 *  and after it, the line pushed AIM_SLACK away from the half it held. */
function halfOf(fraction: number, held?: Aim["zone"]): "before" | "after" {
  const line = 0.5 + (held === "before" ? AIM_SLACK : held === "after" ? -AIM_SLACK : 0);
  return fraction < line ? "before" : "after";
}

/** aimAt reads the pointer against the measured groups. The group is the
 *  one the pointer is in (none: no aim). Within it, the row the aim stood
 *  on (prev) is held until the pointer is AIM_SLACK of a row past its edge.
 *  A row's RIGHT part (from INTO_LINE of its width) is INTO it where
 *  canInto says so; its left part — the whole row where nothing goes into
 *  it — is before it in its top half and after it in its bottom half. Each
 *  line is held: the aim changes side only once the pointer is INTO_SLACK
 *  (across) or AIM_SLACK (down) past it, so a wobble keeps what it had. A
 *  gap between rows is before the lower one, and below the last row is the
 *  group's end. */
export function aimAt(
  groups: readonly GroupBox[],
  x: number,
  y: number,
  prev: Aim | null,
  canInto: (row: string) => boolean,
): Aim | null {
  const g = groups.find((b) => inside(b, x, y));
  if (!g) {
    return null;
  }
  const rows = g.rows;
  let row = prev && prev.group === g.key && prev.row !== null ? rows.find((r) => r.id === prev.row) : undefined;
  if (row) {
    const slack = AIM_SLACK * (row.bottom - row.top);
    if (y < row.top - slack || y >= row.bottom + slack) {
      row = undefined;
    }
  }
  row ??= rows.find((r) => y >= r.top && y < r.bottom);
  if (!row) {
    const below = rows.find((r) => r.top > y);
    if (!below) {
      return { group: g.key, row: null, zone: "end" };
    }
    return { group: g.key, row: below.id, zone: "before" };
  }
  const held = prev && prev.group === g.key && prev.row === row.id ? prev.zone : undefined;
  const fraction = (y - row.top) / Math.max(row.bottom - row.top, 1);
  if (canInto(row.id)) {
    const across = (x - row.left) / Math.max(row.right - row.left, 1);
    const line = INTO_LINE + (held === "into" ? -INTO_SLACK : held === "before" || held === "after" ? INTO_SLACK : 0);
    if (across >= line) {
      return { group: g.key, row: row.id, zone: "into" };
    }
  }
  return { group: g.key, row: row.id, zone: halfOf(fraction, held) };
}

/** What the board is and what it allows, for the card in hand. */
export interface DropContext {
  /** Every group as drawn, the card in hand still in its place. */
  groups: readonly { key: string; ids: readonly string[] }[];
  /** The card in hand. */
  active: string;
  /** The row a row is drawn nested under (a subtask's parent). */
  parentOf: (id: string) => string | undefined;
  /** Whether the card in hand may land under this row as its subtask.
   *  Never asked of its own parent: a subtask always stays among its
   *  siblings. */
  canNest: (parent: string) => boolean;
  /** Whether the card in hand may cross into this group as a card of its
   *  own. Nesting under a parent there is canNest's to answer. */
  canEnter: (group: string) => boolean;
}

/** Drop is what letting go there does: go INTO a card (become its subtask),
 *  or land at a slot — the index in the group's list without the card in
 *  hand, under a parent or top-level (under null). row and edge name the
 *  row the slot was aimed at, and which side of it. */
export type Drop =
  | { kind: "into"; group: string; parent: string }
  | {
      kind: "slot";
      group: string;
      index: number;
      under: string | null;
      row: string | null;
      edge: "top" | "bottom" | "end";
    };

/** resolveDrop turns an aim into what the drop would do, or null where a
 *  drop does nothing or is not allowed — the card's own place, its own
 *  subtasks, into itself or into its own parent, a parent it may not sit
 *  under, a group it may not cross into. The landing card is drawn from
 *  this same answer and the drop commits it, so what is shown is what
 *  happens. */
export function resolveDrop(aim: Aim | null, ctx: DropContext): Drop | null {
  if (!aim) {
    return null;
  }
  const { active, parentOf } = ctx;
  const ids = ctx.groups.find((g) => g.key === aim.group)?.ids;
  if (!ids) {
    return null;
  }
  const origin = ctx.groups.find((g) => g.ids.includes(active));
  const own = parentOf(active) ?? null;
  if (aim.row !== null && aim.row !== active && parentOf(aim.row) === active) {
    return null; // the card's own subtasks travel with it
  }
  if (aim.zone === "into") {
    if (aim.row === null || aim.row === active || aim.row === own || !ctx.canNest(aim.row)) {
      return null;
    }
    // An unfolded parent's subtasks are rows of their own: its right part is
    // the first place under it, a place like any other among them. Only a
    // folded parent, whose subtasks are not drawn, takes the card at the end.
    const i = ids.indexOf(aim.row);
    const next = ids.slice(i + 1).find((id) => id !== active);
    if (next === undefined || parentOf(next) !== aim.row) {
      return { kind: "into", group: aim.group, parent: aim.row };
    }
    const from = origin?.key === aim.group ? ids.indexOf(active) : -1;
    const index = from >= 0 && from <= i ? i : i + 1;
    return { kind: "slot", group: aim.group, index, under: aim.row, row: aim.row, edge: "bottom" };
  }
  let at: number;
  let under: string | null;
  let edge: "top" | "bottom" | "end";
  if (aim.zone === "end" || aim.row === null) {
    at = ids.length;
    under = null;
    edge = "end";
  } else {
    const i = ids.indexOf(aim.row);
    if (i < 0) {
      return null;
    }
    if (aim.zone === "before") {
      at = i;
      under = parentOf(aim.row) ?? null;
      edge = "top";
    } else {
      at = i + 1;
      // Right after a parent whose subtasks are drawn below it is its first
      // subtask's place: a card of its own cannot stand between the two.
      const next = ids[i + 1];
      under = next !== undefined && parentOf(next) === aim.row ? aim.row : (parentOf(aim.row) ?? null);
      edge = "bottom";
    }
  }
  if (under === active) {
    return null;
  }
  const from = origin?.ids.indexOf(active) ?? -1;
  const sameGroup = origin?.key === aim.group;
  // The index in the list without the card in hand.
  const index = sameGroup && from >= 0 && from < at ? at - 1 : at;
  if (under !== null && under !== own && !ctx.canNest(under)) {
    return null;
  }
  if (under === null && !sameGroup && !ctx.canEnter(aim.group)) {
    return null;
  }
  if (sameGroup && index === from && under === own) {
    return null; // where it already stands
  }
  return { kind: "slot", group: aim.group, index, under, row: aim.row, edge };
}

/** applySlot is the groups' order after a slot drop: the card taken out of
 *  its group and put at the slot's index. */
export function applySlot(
  groups: readonly { key: string; ids: readonly string[] }[],
  active: string,
  slot: { group: string; index: number },
): { key: string; ids: string[] }[] {
  return groups.map((g) => {
    const ids = g.ids.filter((id) => id !== active);
    if (g.key === slot.group) {
      ids.splice(Math.min(slot.index, ids.length), 0, active);
    }
    return { key: g.key, ids };
  });
}

// ---- the landing card ----
//
// Where a card would land is drawn as the card itself, outlined, in its
// place among the rows (the Backlog's Landing), and it pushes the rows below
// it down by its height. The aim must not read those pushed rows: the place
// they were pushed to would read as another target, which would move the
// landing card again, and the target would flip under a still pointer. So
// the rows are taken back to where they stand without it (boxesWithoutGhost)
// and the pointer is read in that same frame (pointerInBase); over the
// landing card itself the aim holds.

/** The landing card as drawn, and how far it pushes what is below it (its
 *  height and the gap after it). */
export interface Ghost extends Box {
  shift: number;
}

const sameColumn = (b: { left: number; right: number }, g: Ghost) => b.left < g.right && b.right > g.left;

/** boxesWithoutGhost takes measured groups and rows back to where they
 *  stand without the landing card: everything at or below its top in its
 *  column (the Me board's bands, a Team person's cells) moves up by its
 *  shift, and the group it stands in is that much shorter. */
export function boxesWithoutGhost(groups: readonly GroupBox[], ghost: Ghost | null): GroupBox[] {
  if (!ghost) {
    return [...groups];
  }
  const up = <T extends { top: number; bottom: number; left: number; right: number }>(b: T): T =>
    sameColumn(b, ghost) && b.top >= ghost.top ? { ...b, top: b.top - ghost.shift, bottom: b.bottom - ghost.shift } : b;
  return groups.map((g) => {
    const rows = g.rows.map(up);
    if (!sameColumn(g, ghost)) {
      return { ...g, rows };
    }
    if (g.top >= ghost.top) {
      return { ...up(g), rows };
    }
    if (g.bottom > ghost.top) {
      return { ...g, bottom: g.bottom - ghost.shift, rows };
    }
    return { ...g, rows };
  });
}

/** pointerInBase reads the pointer in the frame of boxesWithoutGhost: below
 *  the landing card in its column it is that much higher, elsewhere it is
 *  as it is — and over the landing card itself it is nowhere new (null):
 *  the aim holds. */
export function pointerInBase(p: Point, ghost: Ghost | null): Point | null {
  if (!ghost || p.x < ghost.left || p.x >= ghost.right || p.y < ghost.top) {
    return p;
  }
  if (p.y < ghost.top + ghost.shift) {
    return null;
  }
  return { x: p.x, y: p.y - ghost.shift };
}

// ---- the press ----

export interface Point {
  x: number;
  y: number;
}

/** What a press on a draggable does, from the first move past the slop. */
export interface PressHandlers {
  /** The pointer travelled DRAG_SLOP: the drag begins here. */
  start: (at: Point) => void;
  move: (at: Point) => void;
  /** Let go after a drag. */
  drop: (at: Point) => void;
  /** Escape, or the browser took the pointer away: nothing is dropped. */
  cancel: () => void;
  /** Let go without a drag. */
  click?: () => void;
}

type PointerLike = Event & { clientX: number; clientY: number; buttons?: number };

/** trackPointer follows one press from its pointerdown (down) on the given
 *  target (the window): a click while the pointer stays within DRAG_SLOP,
 *  else a drag — start, moves, then drop on release or cancel on Escape or
 *  pointercancel — or RELEASE_WAIT after a move with no button held whose
 *  release never came, let go off the window. Escape is caught before anything else on the page hears it.
 *  While pressed the browser's own drag of an image or link
 *  is refused, a drag selects no text, and the click a browser sends after
 *  a drag is let go is swallowed. Returns a function that ends the press
 *  silently. */
export function trackPointer(
  down: { clientX: number; clientY: number },
  h: PressHandlers,
  target: EventTarget = window,
): () => void {
  const x0 = down.clientX;
  const y0 = down.clientY;
  let moved = false;
  const at = (e: Event): Point => ({ x: (e as PointerLike).clientX, y: (e as PointerLike).clientY });
  let lost: ReturnType<typeof setTimeout> | undefined;
  const far = (p: Point) => Math.abs(p.x - x0) >= DRAG_SLOP || Math.abs(p.y - y0) >= DRAG_SLOP;
  const onMove = (e: Event) => {
    // No button held: let go. Firefox may say so in a move of its own ahead
    // of the release (83 ms, recorded on a busy page), so this is not yet a
    // release the page could not see (off the window): the press stands still
    // and waits for it, and only ends with nothing dropped if none comes.
    if ((e as PointerLike).buttons === 0) {
      lost ??= setTimeout(onCancel, RELEASE_WAIT);
      return;
    }
    clearTimeout(lost);
    lost = undefined;
    const p = at(e);
    if (!moved) {
      if (!far(p)) {
        return;
      }
      moved = true;
      h.start(p);
      return;
    }
    h.move(p);
  };
  const refuse = (e: Event) => e.preventDefault();
  const noSelect = (e: Event) => {
    if (moved) {
      e.preventDefault();
    }
  };
  const end = () => {
    clearTimeout(lost);
    target.removeEventListener("pointerdown", onDown, true);
    target.removeEventListener("pointermove", onMove);
    target.removeEventListener("pointerup", onUp);
    target.removeEventListener("pointercancel", onCancel);
    target.removeEventListener("keydown", onKey, true);
    target.removeEventListener("dragstart", refuse);
    target.removeEventListener("selectstart", noSelect);
  };
  const swallowClick = () => {
    const swallow = (e: Event) => {
      e.preventDefault();
      e.stopPropagation();
      target.removeEventListener("click", swallow, true);
    };
    target.addEventListener("click", swallow, true);
    setTimeout(() => target.removeEventListener("click", swallow, true), 0);
  };
  const onUp = (e: Event) => {
    end();
    const p = at(e);
    if (!moved) {
      if (!far(p)) {
        h.click?.();
        return;
      }
      // Let go far from the press with no move seen in between: a drag all
      // the same.
      moved = true;
      h.start(p);
    }
    swallowClick();
    h.drop(p);
  };
  const onCancel = () => {
    end();
    if (moved) {
      h.cancel();
    }
  };
  const onKey = (e: Event) => {
    if ((e as KeyboardEvent).key === "Escape" && moved) {
      // Caught first (capture) and kept: the Escape that cancels a drag is
      // not also the board's "deselect".
      e.preventDefault();
      e.stopPropagation();
      onCancel();
    }
  };
  // Another press while the release is awaited: it was lost.
  const onDown = () => {
    if (lost !== undefined) {
      onCancel();
    }
  };
  target.addEventListener("pointerdown", onDown, true);
  target.addEventListener("pointermove", onMove);
  target.addEventListener("pointerup", onUp);
  target.addEventListener("pointercancel", onCancel);
  target.addEventListener("keydown", onKey, true);
  target.addEventListener("dragstart", refuse);
  target.addEventListener("selectstart", noSelect);
  return end;
}
