import type { Card } from "./providers/types";

/** isPlanning reports a goal, an initiative or an epic — a card the Strategy board
 *  draws and no day board does. Mirrors board.IsPlanning. */
export function isPlanning(c: Pick<Card, "type">): boolean {
  return !!c.type;
}

/** isSubtask reports a task whose parent is a TASK — the one kind of card
 *  that rides another: hidden from the boards, drawn under its parent. A
 *  task under an epic has a parent too and is NOT one (hierarchy.md, H1).
 *
 *  The parent's kind is read off the card's lineage, whose last entry is the
 *  parent, because the day boards never deliver a planning card to look it
 *  up by. No lineage at all — a card made optimistically a moment ago —
 *  reads as a subtask, which is what every card with a parent read as
 *  before. A parent the board does not hold never reaches the client: the
 *  server drops it when it reads the board (board.dropDanglingParents). */
export function isSubtask(c: Pick<Card, "parent" | "lineage" | "reviewOf" | "subtask">): boolean {
  if (!c.parent) {
    return false;
  }
  // A REVIEW card's lineage is the reviewed task's chain, not its own
  // parent's: the server answers for its stray parent (status.subtask).
  if (c.reviewOf && c.subtask !== undefined) {
    return c.subtask;
  }
  const up = c.lineage;
  if (!up || up.length === 0) {
    return true;
  }
  const parent = up[up.length - 1];
  return parent.uid !== c.parent || !parent.type;
}

/** subtaskParent is the TASK a subtask rides — its `parent` — and nothing
 *  for every other card: a task under an epic carries a parent too, and a
 *  board that read it as "the card to nest under" drew the task indented
 *  under nothing, offered it the subtask ×, and unlinked it from its epic on
 *  the first drag. Every component that needs the parent AS A TASK asks
 *  this, not `card.parent`. */
export function subtaskParent(c: Pick<Card, "parent" | "lineage" | "reviewOf" | "subtask">): string | undefined {
  return isSubtask(c) ? c.parent : undefined;
}

/** The slice of a card the subtask-visibility rule reads. */
export interface SubtaskLike {
  team?: string;
  parent?: string;
  startDate?: string;
  sprintStart?: string;
  progress?: number;
}

export interface DayContext {
  today: string;
  day: string;
}

/** subtaskShows decides whether a subtask row belongs under its parent on the
 *  viewed day.
 *
 *  A subtask deferred to a later day stays hidden until that day — scheduling
 *  work ahead is exactly the act of taking it off today's board.
 *
 *  A subtask whose sprint had not STARTED by the viewed day is not there yet
 *  either: rolling the board back must not show work that had not begun.
 *
 *  But a subtask left BEHIND in an earlier sprint does show. It stays in the
 *  sprint it was finished in by design, while its parent carries on — and the
 *  parent's progress bar is derived from exactly these children. Hiding them
 *  left an inherited card reading 90% with no expand arrow and no way to learn
 *  why: the log named subtasks their new owner could not open.
 */
export function subtaskShows(c: SubtaskLike, ctx: DayContext): boolean {
  if (c.startDate && c.startDate > ctx.today && ctx.day < c.startDate) {
    return false;
  }
  if (c.sprintStart && ctx.day < c.sprintStart) {
    return false;
  }
  return true;
}

/** lastSubtaskOf is the last of a parent's subtasks in the board's order
 *  (the order they are drawn in), other than `except` — the card a drop on
 *  a folded parent is moved right after, so it lands as the last subtask
 *  (S22). Null when the parent has no other: the card is its first. */
export function lastSubtaskOf(
  cards: readonly Pick<Card, "itemId" | "parent">[],
  parent: string,
  except: string,
): string | null {
  let last: string | null = null;
  for (const c of cards) {
    if (c.parent === parent && c.itemId !== except) {
      last = c.itemId;
    }
  }
  return last;
}

/** maySubtaskUnder reports whether a drag onto `target`'s right part may
 *  take `active` as its subtask on the Me and Team boards: one level deep
 *  (the target is no subtask, the card has no subtasks of its own —
 *  `activeHasChildren`), not under the parent it already has, and never a
 *  REVIEW card — its place is its task's, and a parent written on it is
 *  redirected to that task (boardservice.Relink), so the drop moved the
 *  original card instead. */
export function maySubtaskUnder(active: Card, target: Card, activeHasChildren: boolean): boolean {
  return (
    !active.reviewOf &&
    !isSubtask(target) &&
    target.itemId !== subtaskParent(active) &&
    !activeHasChildren
  );
}
