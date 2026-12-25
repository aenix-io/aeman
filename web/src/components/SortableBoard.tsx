import {
  Fragment,
  memo,
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
  type ReactNode,
  type Ref,
} from "react";
import { flushSync } from "react-dom";
import type { Card as CardModel } from "../providers/types";
import { subtaskParent } from "../subtasks";
import {
  aimAt,
  applySlot,
  boxesWithoutGhost,
  pointerInBase,
  resolveDrop,
  trackPointer,
  type Aim,
  type Box,
  type Drop,
  type DropContext,
  type GroupBox,
  type Ghost,
  type Point,
  type RowBox,
} from "../dragdrop";
import { Landing } from "./Landing";

/** Where the landing card is drawn: in a group, before a row (null: at the
 *  group's end), at the subtask indent when the drop nests the card. */
interface LandingAt {
  group: string;
  before: string | null;
  nested: boolean;
}

/** landingOf places a drop's landing card among the rows as drawn (the card
 *  in hand still in its place): a slot before the row that follows it once
 *  the card is taken out; a drop into a folded parent right under that
 *  parent, as its last subtask. */
function landingOf(drop: Drop | null, groups: readonly { key: string; ids: readonly string[] }[], active: string): LandingAt | null {
  if (!drop) {
    return null;
  }
  const ids = groups.find((g) => g.key === drop.group)?.ids ?? [];
  const held = ids.filter((id) => id !== active);
  if (drop.kind === "into") {
    const at = held.indexOf(drop.parent);
    return { group: drop.group, before: held[at + 1] ?? null, nested: true };
  }
  return { group: drop.group, before: held[drop.index] ?? null, nested: drop.under !== null };
}

/** homeOf is the landing card at the card's OWN place — where it comes back
 *  to when let go without a drop: lifted and not moved yet, held over its
 *  own place, or over a place it may not go. The card is taken out of the
 *  list, so without it the lifted card would vanish with nothing drawn
 *  (reported 2026-12-14); the Backlog shows its landing card from the lift
 *  on, too. Before the next row that is not the card's own subtask (they
 *  are folded away with it), at the subtask indent when it is a subtask. */
function homeOf(
  groups: readonly { key: string; ids: readonly string[] }[],
  from: string,
  active: string,
  parentOf: (id: string) => string | undefined,
): LandingAt | null {
  const ids = groups.find((g) => g.key === from)?.ids ?? [];
  const at = ids.indexOf(active);
  if (at < 0) {
    return null;
  }
  const before = ids.slice(at + 1).find((id) => parentOf(id) !== active) ?? null;
  return { group: from, before, nested: parentOf(active) !== undefined };
}

const sameLanding = (a: LandingAt | null, b: LandingAt | null) =>
  a === b || (!!a && !!b && a.group === b.group && a.before === b.before && a.nested === b.nested);

/** A group is one drop container (a zone band, or an engineer×zone cell). */
export interface BoardGroup<Meta> {
  /** Stable container id, unique within the board. */
  key: string;
  /** Provider-facing info (zone, engineer) needed to persist a drop. */
  meta: Meta;
  /** Cards currently in this group, in display order. */
  cards: CardModel[];
}

/** Result of a committed drop, handed to the parent to persist. */
export interface DropResult<Meta> {
  card: CardModel;
  fromMeta: Meta;
  toMeta: Meta;
  /** Final per-group ordering of card ids across the whole (visible) board. */
  groups: { meta: Meta; ids: string[] }[];
  /** The itemId the card was dropped under as a subtask — the parent of the
   *  row it was put next to (dragdrop.resolveDrop), exactly as the mark
   *  showed it — or null for a top-level drop. */
  groupUnder: string | null;
}

/** The board as letting go now would leave it: the card in hand where its
 *  landing card stands. With no card in hand, the board as it is. */
export interface AfterDrop {
  cardsOf: (key: string) => CardModel[];
  nested: (card: CardModel) => boolean;
}

function afterDrop<Meta>(
  groups: readonly BoardGroup<Meta>[],
  held: { card: CardModel; at: LandingAt } | null,
  parentOf: (card: CardModel) => string | undefined,
): AfterDrop {
  return {
    cardsOf: (key) => {
      const cards = groups.find((g) => g.key === key)?.cards ?? [];
      if (!held) {
        return cards;
      }
      const rest = cards.filter((c) => c.itemId !== held.card.itemId);
      if (held.at.group !== key) {
        return rest;
      }
      const i = rest.findIndex((c) => c.itemId === held.at.before);
      return i < 0 ? [...rest, held.card] : [...rest.slice(0, i), held.card, ...rest.slice(i)];
    },
    nested: (c) => (held && c.itemId === held.card.itemId ? held.at.nested : parentOf(c) !== undefined),
  };
}

interface SortableBoardProps<Meta> {
  /** Source-of-truth groups derived from board state. */
  groups: BoardGroup<Meta>[];
  /** Renders the container shell + an inner list region for a group.
   *  dropRef MUST be attached to the element that should accept drops (so empty
   *  groups still receive the card); isOver is true while a drop would land in it. */
  renderGroup: (
    group: BoardGroup<Meta>,
    body: ReactNode,
    state: { isOver: boolean; dropRef: Ref<HTMLElement> },
  ) => ReactNode;
  /** Renders a single card (without the drag wiring — that is added here). */
  renderCard: (card: CardModel, group: BoardGroup<Meta>) => ReactNode;
  /** Renders what stands above a card without moving with it. Not part of
   *  the card's drag. */
  renderHead?: (card: CardModel, group: BoardGroup<Meta>) => ReactNode;
  /** Renders gap `at` of a group — 0 above the first card, i+1 after the
   *  i-th — the insert "+" (InsertGap). Return null where there is none.
   *  Not drawn while a card is being dragged. */
  renderGap?: (group: BoardGroup<Meta>, at: number) => ReactNode;
  /** Where a group is cut (zonefold.ts): `node` is drawn before the row
   *  `before` — null: after the last one — and with `folded` that row and
   *  all below it are not drawn. They stay in the group: a drop keeps their
   *  order, and one at the group's end lands right above them, not behind
   *  them. `after` is the board as the drop would leave it, for a cut that
   *  stands, while a card is in hand, where it will. A node that moves so
   *  is marked data-drag-spacer: the rows are read as if it took no room,
   *  or its move would read as another target. */
  cutOf?: (
    group: BoardGroup<Meta>,
    after: AfterDrop,
  ) => { before: string | null; folded: boolean; node: ReactNode } | null;
  /** Optional layout wrapper. Receives every rendered group node keyed by
   *  group.key and arranges them (e.g. the Team grid groups cells into columns).
   *  Defaults to rendering the group nodes in their natural order. */
  renderLayout?: (nodes: Map<string, ReactNode>, groups: BoardGroup<Meta>[]) => ReactNode;
  /** Commit a drop at a place among the cards: persist zone/engineer/position
   *  optimistically. */
  onDrop: (result: DropResult<Meta>) => void;
  /** Commit a drop INTO a card (its right part): the dragged card becomes its
   *  subtask. Absent, no card takes a drop into it. */
  onGroupDrop?: (card: CardModel, parentId: string) => void;
  /** Fires with the lifted card's itemId on drag start and null when the drag
   *  settles — the board folds an expanded parent for the flight. */
  onDragActiveCard?: (cardId: string | null) => void;
  /** Whether the active card may be dropped INTO the target (its right part). */
  canGroup?: (active: CardModel, target: CardModel) => boolean;
  /** Whether the active card may land at a place under this parent row —
   *  next to one of its subtasks, or right after it. Never asked of the
   *  card's own parent. Defaults to canGroup. */
  canNest?: (active: CardModel, parent: CardModel) => boolean;
  /** The row a card is drawn nested under, by its itemId. Defaults to a
   *  subtask's parent task; a board drawing other nested rows ("group by
   *  plan") says its own. */
  parentOf?: (card: CardModel) => string | undefined;
  /** Whether a card may cross from one group into another as a card of its
   *  own. A place the board would refuse is no target — no mark, no drop.
   *  Nesting under a parent is asked separately (canNest). Absent means
   *  every crossing is allowed. */
  canMoveTo?: (card: CardModel, from: Meta, to: Meta) => boolean;
  /** Optional class wrapping the laid-out groups (e.g. a horizontal scroller). */
  scrollClassName?: string;
  /** Whether a card has subtasks: its landing card wears the fold chevron
   *  the card itself shows. */
  hasSubtasks?: (card: CardModel) => boolean;
  /** Whether a card is a RECORD — what it was on a day its team has since
   *  moved past. It cannot be dragged: a card that slid across a day that is
   *  over would be a change to today's board made from a picture. The rest
   *  of the same board is live work and drags as usual. */
  isRecord?: (card: CardModel) => boolean;
}

/** A row of a group: the card as the board draws it, and the press that
 *  lifts it. Memoised on what changes it — the card node the board keeps
 *  and whether it is the one lifted — so a drag redraws no card. */
const Row = memo(function Row({
  id,
  group,
  lifted,
  grabbable,
  onPress,
  children,
}: {
  id: string;
  group: string;
  lifted: boolean;
  grabbable: boolean;
  onPress: (e: ReactPointerEvent<HTMLDivElement>, id: string, group: string) => void;
  children: ReactNode;
}) {
  return (
    <div
      data-drag-row={id}
      data-drag-group={group}
      // What the dnd-kit rows said of themselves: a focusable draggable, or
      // one that does not move (a record).
      role="button"
      tabIndex={0}
      aria-roledescription="draggable card"
      aria-disabled={grabbable ? undefined : true}
      className={`drag-row${grabbable ? " drag-row-grab" : ""}${lifted ? " drag-row-lifted" : ""}`}
      onPointerDown={grabbable ? (e) => onPress(e, id, group) : undefined}
    >
      {children}
    </div>
  );
});

/** Text entry inside a card keeps its own pointer: no drag starts there. */
const OWN_POINTER = "input, textarea, select, [contenteditable=''], [contenteditable='true']";

/** How close to a scroller's edge the pointer scrolls it, and how fast at most. */
const EDGE = 48;
const EDGE_SPEED = 18;

interface Lift {
  id: string;
  card: CardModel;
  from: string;
}

interface Flight {
  lift: Lift;
  pointer: Point;
  boxes: GroupBox[];
  aim: Aim | null;
  drop: Drop | null;
  /** The landing card as drawn, which pushes the rows below it. */
  ghost: Ghost | null;
  /** It and the cuts that move with it, bottom to top: the rows are read,
   *  and the pointer placed, as if none of them took room. */
  spacers: Ghost[];
  scrollers: HTMLElement[];
  frame: number | null;
  remeasure: number | null;
  onScroll: () => void;
  end: () => void;
}

/** scrollersOf lists the element's scrollable ancestors, the page's last. */
function scrollersOf(el: HTMLElement | null): HTMLElement[] {
  const out: HTMLElement[] = [];
  for (let at = el?.parentElement ?? null; at; at = at.parentElement) {
    const s = getComputedStyle(at);
    if (/(auto|scroll|overlay)/.test(`${s.overflowX} ${s.overflowY}`)) {
      out.push(at);
    }
  }
  const page = document.scrollingElement as HTMLElement | null;
  if (page && !out.includes(page)) {
    out.push(page);
  }
  return out;
}

const viewOf = (el: HTMLElement): Box =>
  el === document.scrollingElement
    ? { top: 0, left: 0, bottom: window.innerHeight, right: window.innerWidth }
    : el.getBoundingClientRect();

const clip = (b: Box, by: Box): Box => ({
  top: Math.max(b.top, by.top),
  left: Math.max(b.left, by.left),
  bottom: Math.min(b.bottom, by.bottom),
  right: Math.min(b.right, by.right),
});

/**
 * SortableBoard is the Me and Team boards' drag (S22). A press on a card
 * that travels DRAG_SLOP lifts it: the card is taken out of the list (its
 * place closes up; a parent's subtasks and a Plans head's block are folded
 * away with it), the cursor says it is held, and nothing follows the
 * pointer — as on the Backlog, where it would land is the one thing drawn:
 * the landing card in its place among the rows (Landing). The groups and
 * rows are measured once the lifted card is gone, and again after a
 * scroll, a redraw (a watch frame) or a move of the landing card, always
 * read as they stand without the landing card (dragdrop.boxesWithoutGhost),
 * so the room it takes never reads as another target. Letting go commits
 * exactly what the landing card showed; let go at its own place, nothing.
 */
export function SortableBoard<Meta>({
  groups,
  renderGroup,
  renderCard,
  renderLayout,
  renderGap,
  renderHead,
  cutOf,
  onDrop,
  onGroupDrop,
  onDragActiveCard,
  canGroup,
  canNest,
  canMoveTo,
  scrollClassName,
  isRecord,
  hasSubtasks,
  parentOf: parentOfProp,
}: SortableBoardProps<Meta>) {
  const parentOf = parentOfProp ?? subtaskParent;
  const [lift, setLift] = useState<Lift | null>(null);
  const [overGroup, setOverGroup] = useState<string | null>(null);
  const [landingAt, setLandingAt] = useState<LandingAt | null>(null);
  const root = useRef<HTMLDivElement | null>(null);
  const flight = useRef<Flight | null>(null);
  // The press in progress, from its pointerdown — before it is a drag, and
  // so before there is a flight — ended if the board goes away.
  const press = useRef<(() => void) | null>(null);

  // Fast id → card lookup across every group.
  const cardById = new Map<string, CardModel>();
  for (const g of groups) {
    for (const c of g.cards) {
      cardById.set(c.itemId, c);
    }
  }
  // What a drag started earlier reads: the board as it is NOW, not as it
  // was when the press began.
  const live = useRef({ groups, cardById, parentOf, canGroup, canNest, canMoveTo, cutOf, onDrop, onGroupDrop, onDragActiveCard });
  live.current = { groups, cardById, parentOf, canGroup, canNest, canMoveTo, cutOf, onDrop, onGroupDrop, onDragActiveCard };

  // The group elements, by key, through one stable ref callback each.
  const groupEls = useRef(new Map<string, HTMLElement>());
  const groupRefs = useRef(new Map<string, (el: HTMLElement | null) => void>());
  const refFor = (key: string) => {
    let fn = groupRefs.current.get(key);
    if (!fn) {
      fn = (el) => {
        if (el) {
          el.dataset.dragGroupBox = key;
          groupEls.current.set(key, el);
        } else {
          groupEls.current.delete(key);
        }
      };
      groupRefs.current.set(key, fn);
    }
    return fn;
  };

  // The card in hand as the board holds it NOW: a watch frame may have
  // changed it since the lift.
  const cardNow = (l: Lift) => live.current.cardById.get(l.id) ?? l.card;

  const context = (l: Lift): DropContext => {
    const { groups: gs, cardById: byId, parentOf: under, canGroup: cg, canNest: cn, canMoveTo: cm } = live.current;
    const nest = cn ?? cg;
    const fromMeta = gs.find((g) => g.key === l.from)?.meta;
    return {
      groups: gs.map((g) => ({ key: g.key, ids: g.cards.map((c) => c.itemId) })),
      active: l.id,
      parentOf: (id) => {
        const c = byId.get(id);
        return c ? under(c) : undefined;
      },
      canNest: (id) => {
        const t = byId.get(id);
        return !!t && (nest ? nest(cardNow(l), t) : true);
      },
      canEnter: (key) => {
        const to = gs.find((g) => g.key === key)?.meta;
        if (to === undefined || fromMeta === undefined) {
          return false;
        }
        return cm ? cm(cardNow(l), fromMeta, to) : true;
      },
    };
  };

  // Measure the groups and their rows as they stand, each group clipped to
  // what its scrollers show (a Team cell scrolled out of sight is no target).
  const measure = (f: Flight) => {
    const view = f.scrollers.map(viewOf).reduce(clip, {
      top: -Infinity,
      left: -Infinity,
      bottom: Infinity,
      right: Infinity,
    });
    const boxes: GroupBox[] = [];
    const byKey = new Map<string, GroupBox>();
    for (const g of live.current.groups) {
      const el = groupEls.current.get(g.key);
      if (!el) {
        continue;
      }
      const b = clip(el.getBoundingClientRect(), view);
      if (b.bottom <= b.top || b.right <= b.left) {
        continue;
      }
      const box: GroupBox = { key: g.key, ...b, rows: [] };
      boxes.push(box);
      byKey.set(g.key, box);
    }
    root.current?.querySelectorAll<HTMLElement>("[data-drag-row]").forEach((el) => {
      const box = byKey.get(el.dataset.dragGroup ?? "");
      if (!box) {
        return;
      }
      // The card in hand is hidden (and with it, folded for the flight, a
      // parent's subtasks or a head's block): it is no row to aim at, and
      // the rows are read closed up over its place.
      const r = el.getBoundingClientRect();
      if (el.dataset.dragRow === f.lift.id || r.height === 0) {
        return;
      }
      const row: RowBox = { id: el.dataset.dragRow ?? "", top: r.top, bottom: r.bottom, left: r.left, right: r.right };
      box.rows.push(row);
    });
    for (const b of boxes) {
      b.rows.sort((x, y) => x.top - y.top);
    }
    // The landing card pushes the rows below it: they are read where they
    // stand without it, or the push would read as another target.
    const spacer = (el: HTMLElement): Ghost => {
      const r = el.getBoundingClientRect();
      const gap = parseFloat(el.parentElement ? getComputedStyle(el.parentElement).rowGap : "") || 0;
      return { top: r.top, bottom: r.bottom, left: r.left, right: r.right, shift: r.height + gap };
    };
    const el = root.current?.querySelector<HTMLElement>("[data-drag-ghost]");
    f.ghost = el ? spacer(el) : null;
    f.spacers = [...(root.current?.querySelectorAll<HTMLElement>("[data-drag-spacer]") ?? [])].map(spacer);
    if (f.ghost) {
      f.spacers.push(f.ghost);
    }
    f.spacers.sort((a, b) => b.top - a.top);
    f.boxes = f.spacers.reduce<GroupBox[]>(boxesWithoutGhost, boxes);
  };

  // The end of a folded group is where its drawn rows end: before the first
  // row folded away.
  const aboveFold = (a: Aim | null): Aim | null => {
    if (a?.zone !== "end") {
      return a;
    }
    const g = live.current.groups.find((x) => x.key === a.group);
    const cut = g && live.current.cutOf?.(g, afterDrop(live.current.groups, null, live.current.parentOf));
    return cut?.folded && cut.before !== null ? { group: a.group, row: cut.before, zone: "before" } : a;
  };

  // Read the target at the pointer; redraw the mark only when it changed.
  const aim = (f: Flight) => {
    const ctx = context(f.lift);
    const { cardById: byId, canGroup: cg, onGroupDrop: into } = live.current;
    const own = ctx.parentOf(f.lift.id);
    const canInto = (id: string) => {
      if (!into || id === f.lift.id || id === own) {
        return false;
      }
      const t = byId.get(id);
      return !!t && (cg ? cg(cardNow(f.lift), t) : true);
    };
    // Over the landing card itself the aim holds.
    let p = f.pointer;
    for (const s of f.spacers) {
      const q = pointerInBase(p, s);
      if (q === null && s === f.ghost) {
        return;
      }
      p = q ?? { x: p.x, y: s.top };
    }
    f.aim = aimAt(f.boxes, p.x, p.y, f.aim, canInto);
    const drop = resolveDrop(aboveFold(f.aim), ctx);
    f.drop = drop;
    setOverGroup(drop?.group ?? null);
    const next = landingOf(drop, ctx.groups, f.lift.id) ?? homeOf(ctx.groups, f.lift.from, f.lift.id, ctx.parentOf);
    setLandingAt((cur) => (sameLanding(cur, next) ? cur : next));
  };

  const land = (f: Flight) => {
    f.end();
    press.current = null;
    if (f.frame !== null) {
      cancelAnimationFrame(f.frame);
    }
    if (f.remeasure !== null) {
      cancelAnimationFrame(f.remeasure);
    }
    window.removeEventListener("scroll", f.onScroll, true);
    document.body.classList.remove("board-dragging");
  };

  const settle = () => {
    const f = flight.current;
    flight.current = null;
    if (f) {
      land(f);
    }
    setLift(null);
    setOverGroup(null);
    setLandingAt(null);
    live.current.onDragActiveCard?.(null);
  };

  const commit = (f: Flight) => {
    const drop = f.drop;
    const { lift: l } = f;
    const { groups: gs, cardById: byId, onDrop: dropAt, onGroupDrop: dropInto } = live.current;
    const card = byId.get(l.id);
    if (!card) {
      return; // gone since the lift: nothing to drop
    }
    if (drop?.kind === "into") {
      dropInto?.(card, drop.parent);
      return;
    }
    if (drop?.kind !== "slot") {
      return;
    }
    const metaOf = (key: string) => gs.find((g) => g.key === key)?.meta;
    const fromMeta = metaOf(l.from);
    const toMeta = metaOf(drop.group);
    if (fromMeta === undefined || toMeta === undefined) {
      return;
    }
    const next = applySlot(context(l).groups, l.id, drop);
    dropAt({
      card,
      fromMeta,
      toMeta,
      groups: next.flatMap((g) => {
        const meta = metaOf(g.key);
        return meta === undefined ? [] : [{ meta, ids: g.ids }];
      }),
      groupUnder: drop.under,
    });
  };

  // Scroll a scroller the pointer is near the edge of, every frame while
  // the card is in hand; the scroll it causes re-measures the rows.
  const edgeScroll = (f: Flight) => {
    const p = f.pointer;
    for (const el of f.scrollers) {
      const v = viewOf(el);
      const speed = (d: number) => Math.ceil(((EDGE - d) / EDGE) * EDGE_SPEED);
      let dx = 0;
      let dy = 0;
      if (p.y < v.top + EDGE && p.y >= v.top - EDGE) {
        dy = -speed(Math.max(p.y - v.top, 0));
      } else if (p.y > v.bottom - EDGE && p.y <= v.bottom + EDGE) {
        dy = speed(Math.max(v.bottom - p.y, 0));
      }
      if (p.x >= v.left && p.x <= v.right) {
        if (p.x < v.left + EDGE) {
          dx = -speed(p.x - v.left);
        } else if (p.x > v.right - EDGE) {
          dx = speed(v.right - p.x);
        }
      }
      if (dx !== 0 || dy !== 0) {
        el.scrollBy(dx, dy);
      }
    }
    f.frame = requestAnimationFrame(() => edgeScroll(f));
  };

  const onPress = useCallback((e: ReactPointerEvent<HTMLDivElement>, id: string, group: string) => {
    if (e.button !== 0 || flight.current || (e.target as HTMLElement).closest(OWN_POINTER)) {
      return;
    }
    const card = live.current.cardById.get(id);
    if (!card) {
      return;
    }
    const l: Lift = { id, card, from: group };
    // A press that ended unseen (a click, a release off the window) left
    // nothing listening, but ending it again costs nothing.
    press.current?.();
    const f = {} as Flight;
    f.end = trackPointer(e, {
      start: (p) => {
        f.lift = l;
        f.pointer = p;
        f.boxes = [];
        f.aim = null;
        f.drop = null;
        f.ghost = null;
        f.spacers = [];
        f.frame = null;
        f.remeasure = null;
        // The scrollers around the groups — the Team grid draws its own
        // scroller inside the board, so they are looked up from a group.
        f.scrollers = scrollersOf(groupEls.current.values().next().value ?? root.current);
        f.onScroll = () => {
          if (f.remeasure === null) {
            f.remeasure = requestAnimationFrame(() => {
              f.remeasure = null;
              if (flight.current === f) {
                measure(f);
                aim(f);
              }
            });
          }
        };
        flight.current = f;
        window.getSelection()?.removeAllRanges();
        document.body.classList.add("board-dragging");
        window.addEventListener("scroll", f.onScroll, true);
        f.frame = requestAnimationFrame(() => edgeScroll(f));
        // Drawn at once, not when the page gets to it: the places are measured
        // once the lift is drawn (the layout effect below), and a card let go
        // before that had nowhere to land and went back.
        flushSync(() => {
          setLift(l);
          // The landing card stands at the card's own place from the lift on,
          // before the pointer has named any other.
          const ctx = context(l);
          setLandingAt(homeOf(ctx.groups, l.from, l.id, ctx.parentOf));
          live.current.onDragActiveCard?.(id);
        });
      },
      move: (p) => {
        f.pointer = p;
        aim(f);
      },
      drop: (p) => {
        f.pointer = p;
        aim(f);
        commit(f);
        settle();
      },
      cancel: settle,
    });
    press.current = f.end;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Measure once the lift is drawn (the card dimmed, a parent folded for
  // the flight, the "+" gaps gone), and again whenever the board redraws
  // mid-drag.
  useLayoutEffect(() => {
    const f = flight.current;
    if (!f || !lift) {
      return;
    }
    // A watch frame took the card away, or moved it to another group (its
    // person, its band): the drag is over — a drop would write where it
    // stood at the lift, over what somebody else just did.
    const now = groups.find((g) => g.cards.some((c) => c.itemId === f.lift.id));
    if (!now || now.key !== f.lift.from) {
      settle();
      return;
    }
    measure(f);
    aim(f);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [lift, groups]);

  // The landing card moved: the rows it pushes are measured again (without
  // it). No new aim — the pointer has not moved, and the aim it would read
  // is the one that placed the landing card.
  useLayoutEffect(() => {
    const f = flight.current;
    if (f && lift) {
      measure(f);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [landingAt]);

  // A board unmounted mid-drag — or mid-press, before the drag began —
  // leaves nothing behind on the page.
  useEffect(
    () => () => {
      press.current?.();
      press.current = null;
      const f = flight.current;
      flight.current = null;
      if (f) {
        land(f);
      }
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  );

  // A card's node depends only on what renderCard closes over and the card
  // itself, so it is kept until either changes: the drag's own state never
  // redraws a card.
  const cardNodes = useRef<{
    fn: unknown;
    map: Map<string, { card: CardModel; group: BoardGroup<Meta>; node: ReactNode }>;
  }>({ fn: null, map: new Map() });
  if (cardNodes.current.fn !== renderCard) {
    cardNodes.current = { fn: renderCard, map: new Map() };
  }
  const renderCardKept = (card: CardModel, group: BoardGroup<Meta>): ReactNode => {
    const key = `${group.key}\u0000${card.itemId}`;
    const kept = cardNodes.current.map.get(key);
    if (kept && kept.card === card && kept.group === group) {
      return kept.node;
    }
    const node = renderCard(card, group);
    cardNodes.current.map.set(key, { card, group, node });
    return node;
  };

  const activeId = lift?.id ?? null;
  const after = afterDrop(groups, lift && landingAt ? { card: lift.card, at: landingAt } : null, parentOf);
  const nodes = new Map<string, ReactNode>();
  for (const group of groups) {
    const gap = (at: number) => (renderGap && activeId === null ? renderGap(group, at) : null);
    const here = lift && landingAt?.group === group.key ? landingAt : null;
    const cut = cutOf?.(group, after) ?? null;
    const ghost = (before: string | null) =>
      here && here.before === before ? (
        <div data-drag-ghost="" className={`drag-landing${here.nested ? " drag-landing-nested" : ""}`}>
          <Landing card={lift!.card} subtasks={hasSubtasks?.(lift!.card) ?? false} />
        </div>
      ) : null;
    // The landing card before a row, and the cut above it when the landing
    // card is the first one below the cut.
    const landing = (before: string | null) => {
      const g = ghost(before);
      return g && cut && cut.before === activeId ? (
        <>
          {cut.node}
          {g}
        </>
      ) : (
        g
      );
    };
    const cutAt = cut?.folded ? group.cards.findIndex((c) => c.itemId === cut.before) : -1;
    const shown = cutAt < 0 ? group.cards : group.cards.slice(0, cutAt);
    const landsBelow = !!cut?.folded && !!here && !shown.some((c) => c.itemId === here.before);
    const body = (
      <>
        {gap(0)}
        {shown.map((c, i) => (
          <Fragment key={c.itemId}>
            {landing(c.itemId)}
            {cut?.before === c.itemId && c.itemId !== activeId ? cut.node : null}
            {renderHead?.(c, group)}
            <Row
              id={c.itemId}
              group={group.key}
              lifted={c.itemId === activeId}
              // A record does not move: a drag that cannot land is worse
              // than no drag at all.
              grabbable={!(isRecord?.(c) ?? false)}
              onPress={onPress}
            >
              {renderCardKept(c, group)}
            </Row>
            {gap(i + 1)}
          </Fragment>
        ))}
        {landsBelow ? landing(here!.before) : landing(null)}
        {cut && (cut.folded || cut.before === null) ? cut.node : null}
      </>
    );
    nodes.set(
      group.key,
      <Fragment key={group.key}>
        {renderGroup(group, body, { isOver: overGroup === group.key, dropRef: refFor(group.key) })}
      </Fragment>,
    );
  }

  const laid = renderLayout ? renderLayout(nodes, groups) : groups.map((g) => nodes.get(g.key));
  return (
    // Takes no box of its own (display: contents): the board lays out as
    // if it were not there.
    <div ref={root} className="drag-board">
      {scrollClassName ? <div className={scrollClassName}>{laid}</div> : laid}
    </div>
  );
}
