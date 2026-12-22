import { optimisticTitle } from "../links";
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type ReactNode,
  type Ref,
} from "react";
import {
  cancelPendingCard,
  consumePendingCancel,
  registerPendingCard,
} from "../api/pending";
import { justMade } from "../justmade";
import { clampProgress, clampsProgress, isWorkable } from "../stages";
import { mergeNotes, sameNotes } from "../notes";
import { dayFeedUpdates, type CardFrame } from "../daylog";
import type {
  Board,
  Card as CardModel,
  CardDayLog,
  CardPatch,
  LineageRef,
  Note,
  Provider,
  StageKey,
  ZoneKey,
} from "../providers/types";
import { ZONES, ZONE_ORDER } from "../zones";
import { todayIso, localDateIso } from "../date";
import { isSubtask, lastSubtaskOf, maySubtaskUnder, subtaskParent, subtaskShows } from "../subtasks";
import { currentSprint, previousSprint } from "../sprint";
import { hiddenByFilters, meFilterPasses, moreTasksLabel, onMyDay } from "../meview";
import {
  asksFirst,
  deleteWarning,
  freeSubtasks,
  removeChoices,
  backlogPatch,
  withdrawPatch,
  unaskedRemoval,
  subtaskRemovalPatch,
  subtaskRemovalUndo,
  type RemoveChoice,
} from "../removal";
import { makeCardPlacements, type CardPlacements } from "../placements";
import { displayName, type Avatars, type Names } from "../users";
import { Avatar } from "./Avatar";
import { cardDomainBadge, reviewerCandidates } from "../domains";
import { Card } from "./Card";
import { AddCard } from "./AddCard";
import type { OrderArg } from "../cardorder";
import { selectedByOf, type PresenceMap } from "../presence";
import { InsertGap } from "./InsertGap";
import { cellGaps, gapAnchor, gapsInZone } from "../insertgap";
import { insertedOrder, type Anchor } from "../backlogboard";
import { mayRefuse, mayRemove, sortableWithin } from "../meboard";
import { reviewZone } from "../reviewzone";
import { Dropdown } from "./Dropdown";
import { FilterSelect } from "./FilterSelect";
import { ViewToggle } from "./ViewToggle";
import { teamOptions } from "../filteroptions";
import { placerOf, sprintTeamOf } from "../ownership";
import { useKeptCreated } from "../keptcreated";
import { NotesPanel, type DayEvent, type DayNote } from "./NotesPanel";
import { ConnectDialog } from "./ConnectDialog";
import { RemoveChoiceDialog } from "./RemoveChoiceDialog";
import { ZoneFold } from "./ZoneCut";
import { cutAfter, PLAN_SHOWN, PLAN_ZONES } from "../zonefold";
import { SortableBoard, type BoardGroup, type DropResult } from "./SortableBoard";
import { counterpartOf } from "../counterpart";
import { ParentGroupHead, type GroupAssign } from "./ParentGroupHead";
import { GroupBacklogDialog } from "./GroupBacklogDialog";
import { FoldControls } from "./FoldControls";
import { expandRows, groupedRows, isPlanRow, parentGroupOf, planDrop, planRowUid, reassignable, blockAnchor, type PlanRow } from "../grouping";
import { globalOrderFromGroups, afterIdFor, placeIn } from "./dndOrder";

interface MeBoardProps {
  board: Board;
  provider: Provider;
  me: string;
  /** Viewed day, owned by the App (drives the lazy view fetch + scoped watch). */
  selectedDate: string;
  /** The moment this board is a RECORD of (a past day answered as it stood),
   *  empty on a live board. What it holds cannot be added to. */
  asOf?: string;

  /** "View as" impersonation, owned by the App: the Me fetch carries it as an
   *  explicit user (null = the caller themselves). */
  viewAs: string | null;
  onViewAs: (login: string | null) => void;
  /** Avatars by login (the board roster) for the pickers. */
  avatars: Avatars;
  /** Display names by login (the board roster); a login without one is shown
   *  as is. */
  names: Names;
  /** The Connect dialog's MCP caption, spelled for the board's forge. */
  connectHint: string;
  /** Subscribe to Card watch frames (uid + deleted) so the day feed can
   *  re-ask itself about cards other people changed; returns the
   *  unsubscribe. Own mutations never arrive — the watch suppresses this
   *  tab's echoes. */
  subscribeCardFrames?: (fn: (uid: string, deleted: boolean) => void) => () => void;
  /** Known teams to offer in the team selector. */
  teams: string[];
  /** The Team filter, shared with the Team board and the Backlog: null =
   *  all, else the chosen teams ("" the no-team group); one chosen is also
   *  the team a new card is made on. */
  teamFilter: string[] | null;
  onSetFilter: (keys: string[] | null) => void;
  patchCard: (
    itemId: string,
    patch: Partial<CardModel> | ((c: CardModel) => Partial<CardModel>),
  ) => void;
  addCard: (card: CardModel) => void;
  /** Swap an optimistic card for its server twin in place (keeps the slot). */
  replaceCard: (itemId: string, card: CardModel) => void;
  removeCard: (itemId: string) => void;
  reorderCards: (order: OrderArg) => void;
  reload: () => void;
  onError: (message: string) => void;
  onOpen: (card: CardModel) => void;
  /** "Group by plan": each band draws its tasks under the plan item they
   *  stand in (grouping.ts), and subtasks are not drawn. */
  groupByParent?: boolean;
  /** Opens a plan item's drawer by uid (a group head). */
  onOpenPlan?: (uid: string) => void;
  /** Share the live selection with other boards ("" clears on deselect). */
  onPresence?: (card: string | null) => void;
  /** Others' live selections (login → card uid), drawn on the cards (#290). */
  presence?: PresenceMap;
}

/** Per-group metadata for the Me board: just the destination zone. */
interface MeMeta {
  zone: ZoneKey;
}

const errMessage = (err: unknown) =>
  err instanceof Error ? err.message : String(err);

// The notes pane folds differently per width mode (stacked under the board when
// narrow, a side pane when wide), so its collapsed choice is remembered per
// mode. With nothing stored, the default is collapsed when narrow, open when
// wide.
const NOTES_STACK_MQ = "(max-width: 820px)";
const notesCollapsedKey = (narrow: boolean) =>
  `aeman.notesCollapsed.${narrow ? "narrow" : "wide"}`;
const storedNotesCollapsed = (narrow: boolean): boolean => {
  const v = localStorage.getItem(notesCollapsedKey(narrow));
  return v === null ? narrow : v === "1";
};

// isGone reports a "card not found" failure: the card no longer exists on the
// server, so an optimistic removal must NOT be rolled back (re-adding it would
// resurrect a phantom copy).
const isGone = (err: unknown) => errMessage(err).includes("card not found");

// isComplete mirrors board.Complete: an explicit done, or 100% with no stage
// (or recurrent).
const isComplete = (c: CardModel) =>
  c.stage === "done" ||
  ((!c.stage || c.stage === "recurrent") && (c.progress ?? 0) >= 100);

/** MeBoard is a person's own day: their cards stacked in zone bands + notes. */
export function MeBoard({
  board,
  provider,
  me,
  selectedDate,
  asOf,
  viewAs,
  onViewAs,
  avatars,
  names,
  connectHint,
  subscribeCardFrames,
  teams,
  teamFilter,
  onSetFilter,
  patchCard,
  addCard,
  replaceCard,
  removeCard,
  reorderCards,
  reload,
  onError,
  onOpen,
  groupByParent = false,
  onOpenPlan,
  onPresence,
  presence,
}: MeBoardProps) {
  const [selectedCardId, setSelectedCardId] = useState<string | null>(null);
  // The card whose × is waiting on an answer the person gives in a dialog.
  const [removeChoice, setRemoveChoice] = useState<CardModel | null>(null);
  // Broadcast the selection as shared presence: teammates' Team boards
  // highlight this card with our avatar. Cleared on deselect and unmount.
  useEffect(() => () => onPresence?.(null), []); // eslint-disable-line react-hooks/exhaustive-deps
  // Focus toggle (the meditation glyph by the View-as picker): show only cards
  // that can be worked on right now — drops locked/review/done. Ephemeral,
  // resets to off on reload.
  const [focus, setFocus] = useState(false);
  // Subtask UI state: manually expanded parents, and the parent whose
  // add-subtask form is open (the + button flow).
  const [expandedSubs, setExpandedSubs] = useState<Set<string>>(new Set());
  // "Group by plan": the groups unfolded (folded by default) and the one
  // whose add-a-task form is open, by head row id (grouping.planRowId).
  const [expandedPlans, setExpandedPlans] = useState<Set<string>>(new Set());
  const [addingPlan, setAddingPlan] = useState<string | null>(null);
  // A selected head (S15: the second click on it opens the plan item). Kept
  // apart from the card selection, which is shared as presence (#290).
  const [selectedPlan, setSelectedPlan] = useState<string | null>(null);
  // The head whose × is waiting on the send-to-backlog question.
  const [groupRemove, setGroupRemove] = useState<string | null>(null);
  useEffect(() => {
    if (selectedCardId) {
      setSelectedPlan(null);
    }
  }, [selectedCardId]);
  // The selection is shared live (#290) — a selected group head as the plan
  // item it stands for: the others see it on their heads and on the Strategy
  // board's row.
  useEffect(() => {
    onPresence?.(selectedCardId ?? (selectedPlan ? planRowUid(selectedPlan) || null : null));
  }, [selectedCardId, selectedPlan]); // eslint-disable-line react-hooks/exhaustive-deps
  const [addingSub, setAddingSub] = useState<string | null>(null);
  // Impersonate: view (and act on) the board as another person.
  const impersonated = viewAs;
  const setImpersonated = onViewAs;
  const [impOpen, setImpOpen] = useState(false);
  // MCP / API connect dialog.
  const [connectOpen, setConnectOpen] = useState(false);

  // Notes fold to a header bar on narrow screens
  // and to a slim strip on wide ones. The collapsed choice persists per width
  // mode; crossing the breakpoint restores that mode's remembered (or default)
  // state. The breakpoint matches .me-panes.
  const [notesCollapsed, setNotesCollapsed] = useState(() =>
    storedNotesCollapsed(window.matchMedia(NOTES_STACK_MQ).matches),
  );
  useEffect(() => {
    const mq = window.matchMedia(NOTES_STACK_MQ);
    const onChange = (e: MediaQueryListEvent) =>
      setNotesCollapsed(storedNotesCollapsed(e.matches));
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, []);
  const toggleNotesCollapsed = useCallback(() => {
    const narrow = window.matchMedia(NOTES_STACK_MQ).matches;
    setNotesCollapsed((c) => {
      const next = !c;
      localStorage.setItem(notesCollapsedKey(narrow), next ? "1" : "0");
      return next;
    });
  }, []);
  const impRef = useRef<HTMLDivElement | null>(null);
  const viewMe = impersonated ?? me;

  // A day that ENDED offers nothing to add: a card created there would land
  // on TODAY's board, which is not what the person looking at that day
  // means. The server refuses such a create outright — it cannot tell which
  // team the box belonged to — so the boxes go whenever the board is being
  // read as a record at all, not only where a record card happens to sit.
  const holdsRecords = !!asOf;
  const teamCards = board.cards;
  // Other people with cards — offered in the "View as" impersonate picker.
  const others = useMemo(
    () =>
      [
        ...new Set([
          ...board.members.map((m) => m.login),
          ...board.cards.flatMap((c) => c.assignees),
        ]),
      ]
        .filter((p) => p && p !== me)
        .sort(),
    [board.members, board.cards, me],
  );

  // People to offer when picking a reviewer: everyone seen on the board, plus
  // me — the same roster the Team board's assign menu uses.
  const people = useMemo(() => {
    const set = new Set<string>(board.members.map((m) => m.login));
    for (const card of board.cards) {
      for (const login of card.assignees) {
        set.add(login);
      }
    }
    if (me) {
      set.add(me);
    }
    set.delete("");
    return [...set].sort((a, b) => a.localeCompare(b));
  }, [board.members, board.cards, me]);

  // My cards (any day); when me is empty, everyone's. A parent counts as mine
  // when any of its subtasks is mine, and a delivered parent brings all its
  // subtasks along (mirrors MeView + withSubtasks server-side).
  const mine = useMemo(() => {
    if (!viewMe) {
      return teamCards;
    }
    const owned = new Set<string>();
    for (const c of teamCards) {
      if (c.assignees.includes(viewMe)) {
        owned.add(subtaskParent(c) ?? c.itemId);
      }
    }
    return teamCards.filter((c) => owned.has(subtaskParent(c) ?? c.itemId));
  }, [teamCards, viewMe]);

  // In Me a card shows by the day rule of board.MeView, mirrored card by card
  // in meview.onMyDay (with its own tests). What stays here is the board's
  // own: whose cards these are (mine, above) and the two toggles.
  // What the day draws with no Team filter — what the "N more tasks" button
  // counts against — and what it draws with it (O12).
  // Which team each card stands under (O13), read once per render.
  const place = useMemo(() => placerOf(board.cards), [board.cards]);
  const dayCards = useMemo(
    () => mine.filter((c) => (!focus || isWorkable(c)) && onMyDay(c, board, selectedDate, todayIso(), place)),
    [mine, board, selectedDate, focus, place],
  );
  const filtering = (teamFilter?.length ?? 0) > 0;
  const { kept, keep } = useKeptCreated((teamFilter ?? []).join(","));
  const filterPasses = useCallback(
    (c: CardModel) => kept.has(c.itemId) || meFilterPasses(c, place, teamFilter),
    [place, teamFilter, kept],
  );
  const myCards = useMemo(() => dayCards.filter(filterPasses), [dayCards, filterPasses]);

  const byZone = useMemo(() => {
    const buckets: Record<ZoneKey, CardModel[]> = {
      gray: [],
      green: [],
      yellow: [],
      red: [],
    };
    for (const card of myCards) {
      buckets[card.zone ?? "gray"].push(card);
    }
    return buckets;
  }, [myCards]);

  // Overall completion across the day's cards (a done card counts as 100%) — the
  // thin bar under the zones.
  const dayProgress = useMemo(() => {
    if (myCards.length === 0) {
      return 0;
    }
    const sum = myCards.reduce(
      (s, c) => s + (c.stage === "done" ? 100 : c.progress ?? 0),
      0,
    );
    return Math.round(sum / myCards.length);
  }, [myCards]);

  // Closed/total counts for the day — overall and per zone — for the status bar.
  const dayStats = useMemo(() => {
    const stat = (cards: CardModel[]) => ({
      done: cards.filter((c) => c.stage === "done").length,
      total: cards.length,
    });
    return {
      total: stat(myCards),
      red: stat(byZone.red),
      yellow: stat(byZone.yellow),
      gray: stat(byZone.gray),
      green: stat(byZone.green),
    };
  }, [myCards, byZone]);


  // ---- The day feed --------------------------------------------------------
  // Notes and events for the viewed day arrive as ONE batch (GET /logs) for
  // every visible card — not as a history walk per card. The feed lives here,
  // keyed by the day it answers for; a response landing after the day changed
  // is dropped, and a tmp- note (an optimistic add in flight) survives a
  // refresh the same way card notes do (mergeNotes).
  const [dayFeed, setDayFeed] = useState<{ day: string; cards: Record<string, CardDayLog> }>({
    day: "",
    cards: {},
  });
  const selectedDateRef = useRef(selectedDate);
  selectedDateRef.current = selectedDate;
  const applyDayFeed = useCallback((day: string, cards: Record<string, CardDayLog>) => {
    setDayFeed((cur) => {
      if (day !== selectedDateRef.current) {
        return cur;
      }
      const base = cur.day === day ? cur.cards : {};
      const next = { ...base };
      for (const [uid, entry] of Object.entries(cards)) {
        next[uid] = {
          notes: mergeNotes(entry.notes, base[uid]?.notes),
          events: entry.events,
        };
      }
      return { day, cards: next };
    });
  }, []);
  // The local half of a note mutation: the same optimistic change the card's
  // notes get, applied to the card's day-feed entry.
  const patchDayNotes = (uid: string, fn: (notes: Note[]) => Note[]) =>
    setDayFeed((cur) => {
      const entry = cur.cards[uid] ?? { notes: [], events: [] };
      return {
        ...cur,
        cards: { ...cur.cards, [uid]: { ...entry, notes: fn(entry.notes) } },
      };
    });
  // Re-ask the feed for one card after an own write: the watch echo is
  // suppressed, so the freshly recorded event never streams back.
  const refreshDayLog = (itemId: string) => {
    if (itemId.startsWith("tmp-")) {
      return;
    }
    const day = selectedDateRef.current;
    void provider
      .listDayLogs([itemId], day)
      .then((cards) => applyDayFeed(day, cards))
      .catch(() => {});
  };

  // Refresh a card's log after an own mutation: the day feed always; the
  // card's own WHOLE log only when it is loaded (it backs the card's pane —
  // notes defined = loaded).
  const refreshLog = (itemId: string) => {
    if (itemId.startsWith("tmp-")) {
      return;
    }
    refreshDayLog(itemId);
    if (cardsById.get(itemId)?.notes !== undefined) {
      void provider
        .listLog(itemId)
        .then(({ notes, events }) => patchCard(itemId, { notes, events }))
        .catch(() => {});
    }
  };

  // Subtasks are selectable rows too but never appear in myCards: fall back
  // to the full board state so the notes composer works on them.
  const selectedCard =
    myCards.find((c) => c.itemId === selectedCardId) ??
    board.cards.find((c) => c.itemId === selectedCardId && isSubtask(c)) ??
    null;

  const fail = (err: unknown) => {
    onError(err instanceof Error ? err.message : String(err));
    reload();
  };

  // Progress is one intent; the server clamps (review/locked stay in 10–90),
  // clears a legacy stored done below full, and — when this is a review card —
  // drives the original's review stage. The optimistic patch mirrors the
  // clamps; the re-list converges the linked original.
  // Resolve a card's description links (GitHub refs get titles) for the menu.
  const loadCardLinks = (card: CardModel) =>
    provider.listLinks(card.itemId);

  // Subtasks grouped by parent. The Me board's Team filter applies to
  // subtask rows the same way it applies to cards.
  // The shared rule (subtasks.ts): a subtask keeps its own day visibility
  // even though it rides its parent.
  const subtaskOnDay = (c: CardModel): boolean =>
    subtaskShows(c, { today: todayIso(), day: selectedDate });

  // Every subtask the day would nest with no filter, by parent — what the
  // "N more tasks" button counts against — and the ones the filter keeps.
  const dayChildren = useMemo(() => {
    const m = new Map<string, CardModel[]>();
    for (const c of mine) {
      // Under a TASK only: a task under an epic is a row of its own.
      const under = subtaskParent(c);
      if (!under || !subtaskOnDay(c)) {
        continue;
      }
      const list = m.get(under) ?? [];
      list.push(c);
      m.set(under, list);
    }
    return m;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mine, selectedDate, board]);
  const childrenOf = useMemo(() => {
    const m = new Map<string, CardModel[]>();
    for (const [under, kids] of dayChildren) {
      const kept = kids.filter(filterPasses);
      if (kept.length > 0) {
        m.set(under, kept);
      }
    }
    return m;
  }, [dayChildren, filterPasses]);
  // Rows and nested subtasks alike: what the board would draw unfiltered
  // that the Team filter hides (meview.hiddenByFilters).
  const hiddenCount = hiddenByFilters(dayCards, (id) => dayChildren.get(id) ?? [], filterPasses);

  // The notes machinery sees subtasks too: they never render as zone rows,
  // but their notes and events belong to the day's feed — and their logs must
  // be fetched, or a note added to a subtask never shows up.
  const notesCards = useMemo(() => {
    const out: CardModel[] = [];
    for (const c of myCards) {
      out.push(c, ...(childrenOf.get(c.itemId) ?? []));
    }
    return out;
  }, [myCards, childrenOf]);

  // Card item ids in board (display) order, for grouping notes by card;
  // subtasks group right after their parent.
  const noteCardOrder = useMemo(
    () => [
      ...ZONE_ORDER.flatMap((z) =>
        byZone[z].flatMap((c) => [
          c.itemId,
          ...(childrenOf.get(c.itemId) ?? []).map((s) => s.itemId),
        ]),
      ),
    ],
    [byZone, childrenOf],
  );

  // The day feed reads from the batch state; the date filter stays as a guard
  // (entries are already day-scoped, and an optimistic note composed while
  // looking at another day belongs to today, not the viewed one).
  const dayNotes = useMemo<DayNote[]>(() => {
    const out: DayNote[] = [];
    for (const card of notesCards) {
      for (const note of dayFeed.cards[card.itemId]?.notes ?? []) {
        if (localDateIso(note.createdAt) === selectedDate) {
          out.push({ note, card });
        }
      }
    }
    out.sort((a, b) => a.note.createdAt.localeCompare(b.note.createdAt));
    return out;
  }, [notesCards, dayFeed, selectedDate]);

  // The day's recorded activity events, feeding the same panel as the notes.
  const dayEvents = useMemo<DayEvent[]>(() => {
    const out: DayEvent[] = [];
    for (const card of notesCards) {
      for (const event of dayFeed.cards[card.itemId]?.events ?? []) {
        if (localDateIso(event.at) === selectedDate) {
          out.push({ event, card });
        }
      }
    }
    out.sort((a, b) => a.event.at.localeCompare(b.event.at));
    return out;
  }, [notesCards, dayFeed, selectedDate]);

  // The feed loads in ONE request whenever the set of visible cards or the
  // viewed day changes. The key is the sorted uid list, so reorders and
  // unrelated card patches never re-ask; a response for a day no longer
  // viewed is dropped by applyDayFeed.
  const feedKey = useMemo(
    () =>
      notesCards
        .map((c) => c.itemId)
        .filter((id) => !id.startsWith("tmp-"))
        .sort()
        .join(","),
    [notesCards],
  );
  useEffect(() => {
    if (!feedKey) {
      return;
    }
    let cancelled = false;
    const day = selectedDate;
    void provider
      .listDayLogs(feedKey.split(","), day)
      .then((cards) => {
        if (!cancelled) {
          applyDayFeed(day, cards);
        }
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [feedKey, selectedDate, provider, applyDayFeed]);

  // Foreign changes land in the feed live: App relays every Card watch frame
  // (own echoes never arrive — the watch is keyed by this tab's client id —
  // but a DELETED of a card gone from the board does, G87, and dropping its
  // entry again is harmless).
  // A burst of frames is coalesced for a beat and the changed cards re-asked
  // in ONE batch; a DELETED card's entry is dropped rather than left stale.
  const feedSet = useMemo(() => new Set(feedKey ? feedKey.split(",") : []), [feedKey]);
  const feedSetRef = useRef(feedSet);
  feedSetRef.current = feedSet;
  useEffect(() => {
    if (!subscribeCardFrames) {
      return;
    }
    let pending: CardFrame[] = [];
    let timer: number | null = null;
    const flush = () => {
      timer = null;
      const frames = pending;
      pending = [];
      const { drop, refresh } = dayFeedUpdates(frames, feedSetRef.current);
      if (drop.length > 0) {
        setDayFeed((cur) => {
          if (!drop.some((uid) => uid in cur.cards)) {
            return cur;
          }
          const cards = { ...cur.cards };
          for (const uid of drop) {
            delete cards[uid];
          }
          return { ...cur, cards };
        });
      }
      if (refresh.length > 0) {
        const day = selectedDateRef.current;
        void provider
          .listDayLogs(refresh, day)
          .then((cards) => applyDayFeed(day, cards))
          .catch(() => {});
      }
    };
    const unsubscribe = subscribeCardFrames((uid, deleted) => {
      pending.push({ uid, deleted });
      if (timer === null) {
        timer = window.setTimeout(flush, 200);
      }
    });
    return () => {
      unsubscribe();
      if (timer !== null) {
        window.clearTimeout(timer);
      }
    };
  }, [subscribeCardFrames, provider, applyDayFeed]);


  // Listings are board rows without the body; the Card pane needs it, so the
  // moment a card is selected without one, fetch it. An empty description
  // answers as "" and settles the effect (undefined = not loaded).
  const bodyRequested = useRef<Set<string>>(new Set());
  useEffect(() => {
    const c = selectedCardId ? cardsById.get(selectedCardId) : undefined;
    if (
      !c ||
      c.description !== undefined ||
      c.itemId.startsWith("tmp-") ||
      bodyRequested.current.has(c.itemId)
    ) {
      return;
    }
    bodyRequested.current.add(c.itemId);
    void provider
      .getCard(c.itemId)
      .then((full) => {
        patchCard(c.itemId, { description: full.description ?? "" });
      })
      .finally(() => {
        // Cleared on failure too: re-selecting the card retries. This pane
        // asserts "no description" when it has none — it must never keep
        // asserting that because one request failed.
        bodyRequested.current.delete(c.itemId);
      });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedCardId, board.cards]);

  // The card's own pane shows the WHOLE log; like the body, it is fetched the
  // moment a card is selected without one (notes undefined = not loaded). The
  // day feed never writes these fields — day-scoped data must not pose as the
  // full history.
  const logRequested = useRef<Set<string>>(new Set());
  useEffect(() => {
    const c = selectedCardId ? cardsById.get(selectedCardId) : undefined;
    if (
      !c ||
      c.notes !== undefined ||
      c.itemId.startsWith("tmp-") ||
      logRequested.current.has(c.itemId)
    ) {
      return;
    }
    logRequested.current.add(c.itemId);
    void provider
      .listLog(c.itemId)
      .then(({ notes, events }) => {
        patchCard(c.itemId, { notes, events });
      })
      .catch(() => {})
      .finally(() => {
        logRequested.current.delete(c.itemId);
      });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedCardId, board.cards]);

  const subsOpen = (id: string) => expandedSubs.has(id);

  // A parent dragged with its list open folds for the flight (the whole
  // block moving with the ghost is unwieldy) and unfolds where it lands.
  const foldedForDrag = useRef<string | null>(null);
  const handleDragActive = (id: string | null) => {
    if (id && expandedSubs.has(id)) {
      foldedForDrag.current = id;
      setExpandedSubs((cur) => {
        const next = new Set(cur);
        next.delete(id);
        return next;
      });
    } else if (id === null && foldedForDrag.current) {
      const back = foldedForDrag.current;
      foldedForDrag.current = null;
      setExpandedSubs((cur) => new Set(cur).add(back));
    }
  };

  // A create ack swaps the optimistic tmp id for the real one; UI state keyed
  // by the tmp id (selection, expanded lists, an open add-subtask form) must
  // follow, or the + flow collapses mid-typing.
  const migrateCardId = (tempId: string, realId: string) => {
    setSelectedCardId((cur) => (cur === tempId ? realId : cur));
    setExpandedSubs((cur) => {
      if (!cur.has(tempId)) {
        return cur;
      }
      const next = new Set(cur);
      next.delete(tempId);
      next.add(realId);
      return next;
    });
    setAddingSub((cur) => (cur === tempId ? realId : cur));
  };




  const toggleSubs = (id: string) =>
    setExpandedSubs((cur) => {
      const next = new Set(cur);
      if (next.has(id)) {
        next.delete(id);
      } else {
        next.add(id);
      }
      return next;
    });

  // A drag dwelling over a card opens its subtask drop area; leaving closes it.
  // A card may take the dragged card as a subtask unless depth would exceed
  // one level (the target is already a subtask, or the dragged card has its
  // own subtasks) — a drop onto a card's right part only offers valid targets.
  const canGroup = (active: CardModel, target: CardModel) =>
    maySubtaskUnder(active, target, (childrenOf.get(active.itemId) ?? []).length > 0) &&
    // Not across zones: a card nested under a parent elsewhere renders under
    // that parent, which is the crossing this board does not allow — by
    // another name (meboard.sortableWithin).
    sortableWithin(active.zone ?? "gray", target.zone ?? "gray");

  // itemId → card, for resolving a drop's neighbours.
  const cardsById = useMemo(
    () => new Map(board.cards.map((c) => [c.itemId, c])),
    [board.cards],
  );

  // Space expands/collapses the selected card's subtask list.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== " " || !selectedCardId) {
        return;
      }
      const t = e.target as HTMLElement;
      if (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.isContentEditable) {
        return;
      }
      if (!(childrenOf.get(selectedCardId) ?? []).length) {
        return;
      }
      e.preventDefault();
      toggleSubs(selectedCardId);
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedCardId, childrenOf]);

  // Group a dropped card as a subtask; the server enforces depth.
  const handleGroup = (card: CardModel, parentId: string) => {
    if (card.itemId === parentId || subtaskParent(card) === parentId) {
      return;
    }
    patchCard(card.itemId, { parent: parentId });
    setExpandedSubs((cur) => new Set(cur).add(parentId));
    // Dropped on the parent itself, the card goes in as its LAST subtask
    // (S22): subtasks are drawn in the board's order, and a re-parent alone
    // leaves the card's place wherever it stood. The parent and the place
    // are ONE request — one commit, and nothing half-done if it fails.
    const last = lastSubtaskOf(board.cards, parentId, card.itemId);
    if (last) {
      const ids = board.cards.map((c) => c.itemId).filter((id) => id !== card.itemId);
      ids.splice(ids.indexOf(last) + 1, 0, card.itemId);
      reorderCards(ids);
    }
    void provider
      .moveTo(card.itemId, last ? { after: last, parent: parentId } : { parent: parentId })
      .then(() => reload())
      .catch((err: unknown) => {
        onError(errMessage(err));
        reload();
      });
  };

  // Create a card directly as a subtask (inherits the parent's team and zone,
  // assigned to the viewer so it stays on this board). An optimistic copy
  // shows at the end of the list instantly; the server card replaces it.
  const handleCreateSubtask = (parent: CardModel, title: string) => {
    const tempId = `tmp-${new Date().toISOString()}`;
    addCard({
      itemId: tempId,
      title: optimisticTitle(title),
      assignees: viewMe ? [viewMe] : [],
      zone: parent.zone ?? "gray",
      team: parent.team,
      parent: parent.itemId,
      startDate: selectedDate,
      day: selectedDate,
      sprintStart: parent.sprintStart,
      progress: 0,
    });
    // The parent's derived bar counts the newcomer at 0% right away
    // (mirrors the server's syncParentProgress — including reopening a
    // complete parent, since the fresh subtask is open work).
    const kids = board.cards.filter((c) => c.parent === parent.itemId);
    const sum = kids.reduce(
      (acc, k) => acc + (isComplete(k) ? 100 : k.progress ?? 0),
      0,
    );
    const derived = Math.floor((sum * 90) / ((kids.length + 1) * 100));
    const reopen = isComplete(parent);
    if (derived !== (parent.progress ?? 0) || reopen) {
      patchCard(parent.itemId, {
        progress: derived,
        ...(reopen ? { stage: undefined } : {}),
      });
    }

    const created = provider.createCard({
      title,
      team: parent.team ?? null,
      zone: parent.zone ?? "gray",
      start: selectedDate,
      day: selectedDate,
        assigneeLogin: viewMe || null,
      parent: parent.itemId,
    });
    // Mutations fired against the tmp id (a quick reorder, a rename) wait in
    // the pending registry for the real uid instead of erroring out.
    registerPendingCard(tempId, created.then((c) => c.itemId));
    created
      .then((c) => {
        if (consumePendingCancel(tempId)) {
          removeCard(tempId);
          void provider.deleteCard(c.itemId).catch(() => {});
          return;
        }
        replaceCard(tempId, c);
        migrateCardId(tempId, c.itemId);
      })
      .catch((err: unknown) => {
        removeCard(tempId);
        onError(errMessage(err));
      });
  };

  // Mirror the server's derived-progress rule (board.DerivedProgress) so a
  // parent's bar moves the instant a subtask's does; the server converges it.
  const syncParentBar = (child: CardModel, childValue: number) => {
    const under = subtaskParent(child);
    if (!under) {
      return;
    }
    const parent = cardsById.get(under);
    if (!parent || isComplete(parent)) {
      return;
    }
    const kids = board.cards.filter((c) => c.parent === under);
    if (kids.length === 0) {
      return;
    }
    const sum = kids.reduce(
      (acc, k) =>
        acc +
        (k.itemId === child.itemId
          ? childValue
          : isComplete(k)
            ? 100
            : k.progress ?? 0),
      0,
    );
    const derived = Math.floor((sum * 90) / (kids.length * 100));
    if (derived !== (parent.progress ?? 0)) {
      patchCard(parent.itemId, { progress: derived });
    }
  };

  const handleProgress = (card: CardModel, raw: number) => {
    let value = clampProgress(card.stage, raw);
    // A parent's bar cannot be dragged to done while subtasks are open (the
    // server guard); it tops out at 90 until every subtask is closed.
    if (
      value >= 100 &&
      board.cards.some((k) => k.parent === card.itemId && !isComplete(k))
    ) {
      value = 90;
    }
    const prev: Partial<CardModel> = { progress: card.progress, stage: card.stage };
    const patch: Partial<CardModel> = { progress: value };
    if (value < 100 && card.stage === "done") {
      patch.stage = undefined;
    }
    patchCard(card.itemId, patch);
    syncParentBar(card, value);
    void provider
      .patchCard(card.itemId, { progress: value })
      .then((updated) => {
        addCard(updated);
        refreshLog(card.itemId);
        // A review card's progress drives the original's stage server-side,
        // and a subtask's drives its parent's derived bar.
        if (card.reviewOf || isSubtask(card)) {
          reload();
        }
      })
      .catch((err: unknown) => {
        patchCard(card.itemId, prev);
        if (isSubtask(card)) {
          reload(); // the parent's optimistic derived bar needs the truth back
        }
        onError(errMessage(err));
      });
  };

  // Stage is one intent; the server derives done (clears stage + fills 100),
  // knocks a full review/locked card to 90, and cancels the linked review card
  // when the original leaves review. The optimistic patch mirrors the local
  // effects; the re-list converges the linked-card cascade.
  const handleStage = (
    card: CardModel,
    stage: StageKey | null,
    recurrence?: "" | "week" | "month",
  ) => {
    const prev: Partial<CardModel> = {
      stage: card.stage,
      progress: card.progress,
      recurrence: card.recurrence,
    };
    // Done on a recurrent card completes the iteration but keeps the
    // recurrence (mirrors the server): only the progress fills.
    const patch: Partial<CardModel> = {
      stage:
        stage === "done"
          ? card.stage === "recurrent"
            ? "recurrent"
            : undefined
          : stage ?? undefined,
    };
    // The recurrent picker carries the cycle; any other stage sheds it
    // (mirrors the server's applyStage).
    if (stage === "recurrent") {
      patch.recurrence = recurrence ?? "";
    } else if (stage !== "done" && card.recurrence) {
      patch.recurrence = "";
    }
    if (stage === "done") {
      patch.progress = 100;
    }
    if (clampsProgress(stage)) {
      // The 10-90 clamp is stored on stage pick (mirrors board.ApplyStage).
      patch.progress = clampProgress(stage, card.progress ?? 0);
    }
    patchCard(card.itemId, patch);
    syncParentBar(card, stage === "done" ? 100 : patch.progress ?? card.progress ?? 0);
    const leavingReview = card.stage === "review" && stage !== "review";
    // Entering review re-review reactivates a completed linked review card
    // server-side (progress → 0, round bumped); re-list so it converges.
    const enteringReview = stage === "review" && card.stage !== "review";
    const hasLinkedReview = board.cards.some((c) => c.reviewOf === card.itemId);
    void provider
      .patchCard(card.itemId, {
        stage: stage ?? "",
        ...(stage === "recurrent" ? { recurrence: recurrence ?? "" } : {}),
      })
      .then((updated) => {
        addCard(updated);
        refreshLog(card.itemId);
        if (
          leavingReview ||
          (enteringReview && hasLinkedReview) ||
          card.reviewOf ||
          isSubtask(card)
        ) {
          reload();
        }
      })
      .catch((err: unknown) => {
        patchCard(card.itemId, prev);
        if (isSubtask(card)) {
          reload(); // the parent's optimistic derived bar needs the truth back
        }
        onError(errMessage(err));
      });
  };

  // "In Progress" is the implicit status (no stage, progress in [10, 90]) —
  // one action; the server clears the stage, nudges progress into the band,
  // cancels a linked review card and syncs a review card's original.
  const handleInProgress = (card: CardModel) => {
    const cur = card.progress ?? 0;
    let value = cur;
    if (cur < 10) {
      value = 10;
    } else if (card.stage === "done" || cur >= 100) {
      value = 90;
    }
    const prev: Partial<CardModel> = { stage: card.stage, progress: card.progress };
    patchCard(card.itemId, { stage: undefined, progress: value });
    syncParentBar(card, value);
    void provider
      .setInProgress(card.itemId)
      .then((updated) => {
        addCard(updated);
        refreshLog(card.itemId);
        if (card.stage === "review" || card.reviewOf || isSubtask(card)) {
          reload();
        }
      })
      .catch((err: unknown) => {
        patchCard(card.itemId, prev);
        if (isSubtask(card)) {
          reload(); // the parent's optimistic derived bar needs the truth back
        }
        onError(errMessage(err));
      });
  };

  // Moving a card between teams also joins the new team's current sprint
  // (server-side), so it stays visible instead of dropping off when its old
  // sprint predates the new team's current one. Mirror both optimistically.
  const handleSetTeam = (card: CardModel, team: string | null) => {
    const prev: Partial<CardModel> = {
      team: card.team,
      sprintStart: card.sprintStart,
    };
    // The sprint of the team it will stand under (O13): the one given, else
    // — its own team taken off — the plan item's above it.
    const sprintStart = currentSprint(board, sprintTeamOf(card, board.cards, team ?? "")) ?? selectedDate;
    patchCard(card.itemId, { team: team ?? undefined, sprintStart });
    void provider
      .patchCard(card.itemId, { team: team ?? "" })
      .then(addCard)
      .catch((err: unknown) => {
        patchCard(card.itemId, prev);
        onError(errMessage(err));
      });
  };

  // Demote a Me card to its team's previous sprint instead of deleting it
  // (mirrors handleGridDelete in TeamBoard.tsx): all dates pulled along, so
  // it leaves today's board and is found by stepping back; the server records
  // the move and the re-list converges its outcome.
  // releaseCard hands the card to the server's smart × and takes what it
  // decides. The re-list brings back whatever the rule did.
  const releaseCard = (card: CardModel) => {
    // Show the outcome at once, as every other × on this board does: the
    // card leaves the working area (the server clears assignee, sprint and
    // the dates).
    const prev: Partial<CardModel> = subtaskRemovalUndo(card) as Partial<CardModel>;
    // A subtask leaves the GROUP here (G57), and what else goes with it is
    // the same answer the Team board gets — the server's fields, from one
    // place.
    patchCard(
      card.itemId,
      isSubtask(card)
        ? subtaskRemovalPatch(card, gridCtx(card))
        : {
            assignees: [],
            sprintStart: undefined,
            startDate: undefined,
            day: undefined,
          },
    );
    void provider
      .removeCard(card.itemId, isSubtask(card) ? undefined : "unassign")
      .then(() => reload())
      .catch((err: unknown) => {
        if (isGone(err)) {
          return;
        }
        patchCard(card.itemId, prev);
        onError(errMessage(err));
      });
  };

  // The ×. As on the Team board, a worked-on card is not taken off the board
  // silently: the person is asked which answer they mean. What the × then DOES is decided in one place for every
  // board (removeChoices): the card goes back to its backlog, or it is
  // deleted. removalOf answers only the narrower
  // question of who asks: "ask" puts the two-way question to the person (the
  // Card shows no "Delete?" of its own in front of it — see boardAsks), and
  // a subtask, having no history of its own, never opens it.

  // placementsFor: the assign menu's placement section — one shared
  // factory (makeCardPlacements), so the boards cannot drift apart.
  const placementsFor = (card: CardModel): CardPlacements | undefined => {
    return makeCardPlacements(card, {
      provider,
      patchCard,
      reload,
      onError,
      errMessage,
    });
  };

  // The sprints of the team the card stands under (O13).
  const gridCtx = (card: CardModel) => ({
    current: currentSprint(board, sprintTeamOf(card, board.cards)) ?? undefined,
    previous: previousSprint(board, sprintTeamOf(card, board.cards)) ?? undefined,
    today: todayIso(),
  });
  // What the × actually does to a team card here — the same answer the Team
  // board gets, from the same place (removeChoices, mirroring
  // boardservice.Remove). This board used to decide on its own and sent
  // everything that was not demotable to DELETE /cards/{uid}, destroying a
  // card the other board would have kept: one gesture, two boards, opposite
  // outcomes.
  const choicesFor = (card: CardModel): RemoveChoice[] =>
    removeChoices(card, gridCtx(card));

  const handleDelete = (card: CardModel, chosen?: RemoveChoice) => {
    // A just-created optimistic card has no server twin yet: drop it locally
    // (deleting it via the API would 404 and resurrect a phantom copy).
    if (card.itemId.startsWith("tmp-")) {
      cancelPendingCard(card.itemId);
      removeCard(card.itemId);
      return;
    }
    // Withdrawing a review: the review card goes and its task leaves review,
    // back to In progress (K10) — both shown at once. The server does the
    // same through the ×'s off-board (boardservice.withdrawReview).
    if (chosen === "withdraw") {
      const task = board.cards.find((c) => c.itemId === card.reviewOf);
      removeCard(card.itemId);
      if (task) {
        patchCard(task.itemId, withdrawPatch(task));
      }
      void provider.removeCard(card.itemId, "off-board").catch((err: unknown) => {
        if (!isGone(err)) {
          onError(errMessage(err));
        }
        reload();
      });
      return;
    }
    // Work finished in the sprint before this one, and only marked done
    // now: the card goes back to where the work happened.
    if (chosen === "finished-earlier") {
      void provider
        .finishedEarlier(card.itemId)
        .then(() => reload())
        .catch((err: unknown) => {
          onError(errMessage(err));
          reload();
        });
      return;
    }
    // The answer that destroys nothing: the task goes back to its team's
    // backlog — nobody, no day, no sprint (K3) — through the ×'s own action,
    // the unassign intent (removal.removeIntent).
    if (chosen === "backlog") {
      patchCard(card.itemId, backlogPatch(card, board.cards));
      void provider.removeCard(card.itemId, "unassign").catch((err: unknown) => {
        if (isGone(err)) {
          return;
        }
        onError(errMessage(err));
        reload();
      });
      return;
    }
    // The × asks BEFORE it acts, whatever it is about to do, and the dialog
    // names the act. It acts alone only when there is nothing to decide: one
    // answer, on a card made today that nobody has touched (asksFirst).
    // Withdrawing a review always asks: it changes the TASK, not this card.
    if (!chosen && (asksFirst(card, justMade(card.itemId)) || choicesFor(card).includes("withdraw"))) {
      setRemoveChoice(card);
      return;
    }
    // Unasked (a card made today that nobody touched), the card's own first
    // answer stands — the same one the dialog would have put at the top.
    const choice = chosen ?? unaskedRemoval(choicesFor(card));
    if (!choice) {
      return;
    }
    // Anything but destroying it is the release: a subtask taken out of its
    // group.
    if (choice !== "off-board") {
      releaseCard(card);
      return;
    }
    // The server cascades the delete to a linked review card and names what
    // else goes with it: one question for all of it, one request.
    const linkedReview = board.cards.find((c) => c.reviewOf === card.itemId);
    // The dialog has already asked, in its own words and with the loss
    // spelled out on its danger button; a browser confirm behind it is a
    // second question for one gesture.
    const warning = chosen ? null : deleteWarning(card, linkedReview?.title ?? null);
    if (warning && !window.confirm(warning)) {
      return;
    }
    removeCard(card.itemId);
    if (linkedReview) {
      removeCard(linkedReview.itemId);
    }
    // The server releases the subtasks (they return standalone, sliding into
    // the parent's slot); mirror both locally while the delete round-trips.
    const freed = freeSubtasks(board.cards, card.itemId);
    for (const f of freed) {
      patchCard(f.itemId, f.patch);
    }
    if (freed.length > 0) {
      const freedIds = new Set(freed.map((f) => f.itemId));
      const order: string[] = [];
      for (const c of board.cards) {
        if (freedIds.has(c.itemId)) {
          continue;
        }
        if (c.itemId === card.itemId) {
          order.push(...freed.map((f) => f.itemId));
          continue;
        }
        order.push(c.itemId);
      }
      reorderCards(order);
    }
    void provider.deleteCard(card.itemId).catch((err: unknown) => {
      if (isGone(err)) {
        return;
      }
      addCard(card);
      if (linkedReview) {
        addCard(linkedReview);
      }
      onError(errMessage(err));
    });
  };

  // Item ids of cards that already have a linked review card (delete cascades).
  const reviewedItemIds = useMemo(() => {
    const s = new Set<string>();
    for (const c of board.cards) {
      if (c.reviewOf) {
        s.add(c.reviewOf);
      }
    }
    return s;
  }, [board.cards]);

  // Reviewer suggestions: people on the same team as the card, minus its own
  // assignee(s). The picker also accepts a free-text login.
  // Assignees of a card's linked review counterpart: an original's reviewer(s),
  // or a review card's implementer(s).
  // The small avatar's people (counterpart.ts): the linked card when the
  // board holds it, else what the server said on the card itself.
  const counterpartAssigneesFor = (card: CardModel): string[] => counterpartOf(card, board.cards);

  // Reassign the linked review card to another person, or (login = null) delete
  // it — driven from the counterpart avatar's menu. One intent either way; the
  // server resolves the linked card itself (send-to-review reassigns when a
  // review card already exists).
  const handleSetReviewAssignee = (card: CardModel, login: string | null) => {
    const reviewCard = board.cards.find((c) => c.reviewOf === card.itemId);
    if (login === null) {
      if (!reviewCard) {
        return;
      }
      removeCard(reviewCard.itemId);
      void provider
        .removeReviewer(card.itemId)
        .then(addCard)
        .catch((err: unknown) => {
          addCard(reviewCard);
          onError(errMessage(err));
        });
      return;
    }
    if (!reviewCard) {
      // No review yet — assigning a reviewer sends the card to review.
      handleSendToReview(card, login);
      return;
    }
    const prev = reviewCard.assignees;
    patchCard(reviewCard.itemId, { assignees: [login] });
    void provider
      .sendToReview(card.itemId, login, selectedDate, reviewZone(card.zone))
      .then((updated) => {
        addCard(updated);
        // Re-sending a passed card to the same reviewer reactivates their
        // review card server-side (progress reset to 0, round bumped, the
        // original put back on review). Those effects touch more than the
        // returned card, so re-list to converge them in the UI.
        reload();
      })
      .catch((err: unknown) => {
        patchCard(reviewCard.itemId, { assignees: prev });
        onError(errMessage(err));
      });
  };

  // Send a card to review: one action — the server creates the linked review
  // card and puts the original on the review stage. The review card lands in
  // the card's own zone when it is planned or urgent, else in the reviewer's
  // unplanned zone (reviewzone.ts, R8). Both
  // effects are mirrored optimistically; the re-list converges the original's
  // server-side state.
  const handleSendToReview = (card: CardModel, reviewerLogin: string) => {
    const team = card.team ?? null;
    const zone: ZoneKey = reviewZone(card.zone);
    // The sprint of the team the card stands under (O13).
    const sprintStart = currentSprint(board, sprintTeamOf(card, board.cards)) ?? selectedDate;
    const title = `review: ${card.title}`;
    const tempId = `tmp-${new Date().toISOString()}`;
    const optimistic: CardModel = {
      itemId: tempId,
      // A bare GitHub reference reads as its readable label at once; the
      // server's background resolve renames it to the real title shortly.
      title: optimisticTitle(title),
      assignees: [reviewerLogin],
      zone,
      day: selectedDate,
      startDate: selectedDate,
      sprintStart,
      team: team ?? undefined,
      reviewOf: card.itemId,
      createdAt: new Date().toISOString(),
      description: "",
      notes: [],
    };
    addCard(optimistic);
    const prevOriginal: Partial<CardModel> = {
      stage: card.stage,
      progress: card.progress,
    };
    patchCard(card.itemId, {
      stage: "review",
      // The band, asked for rather than restated: the server clamps BOTH
      // edges (a 0% card sent to review is stored at 10), and a copy of this
      // rule that knows only the top edge shows a 0 the board does not have.
      progress: clampProgress("review", card.progress ?? 0),
    });
    void provider
      .sendToReview(card.itemId, reviewerLogin, selectedDate, zone)
      .then((created) => {
        replaceCard(tempId, created);
        migrateCardId(tempId, created.itemId);
        reload();
      })
      .catch((err: unknown) => {
        removeCard(tempId);
        patchCard(card.itemId, prevOriginal);
        onError(errMessage(err));
      });
  };

  // The 4 sortable groups: one per zone, in ZONE_ORDER (top → bottom).
  // An expanded parent's subtasks follow it as indented rows of the same zone
  // band (a subtask has no zone placement of its own).
  // "Group by plan" (grouping.ts): each band is drawn as its groups' head
  // rows — the cards nested under them when unfolded — and the loose cards.
  // plan.heads holds every head row with the band it stands in; plan.parent
  // the head row each drawn card nests under.
  const plan = useRef({
    heads: new Map<string, PlanRow & { zone: ZoneKey }>(),
    parent: new Map<string, string>(),
  });
  const groups = useMemo<BoardGroup<MeMeta>[]>(
    () => {
      const heads = new Map<string, PlanRow & { zone: ZoneKey }>();
      const parent = new Map<string, string>();
      const out = ZONE_ORDER.map((zone) => {
        if (groupByParent) {
          // Grouped, the band draws no subtasks at all.
          const r = groupedRows(zone, byZone[zone], (id) => expandedPlans.has(id) || addingPlan === id);
          for (const [id, h] of r.heads) {
            heads.set(id, { ...h, zone });
          }
          for (const [id, row] of r.parentOf) {
            parent.set(id, row);
          }
          return { key: zone, meta: { zone }, cards: r.rows };
        }
        return {
          key: zone,
          meta: { zone },
          cards: byZone[zone].flatMap((c) =>
            subsOpen(c.itemId) ? [c, ...(childrenOf.get(c.itemId) ?? [])] : [c],
          ),
        };
      });
      plan.current = { heads, parent };
      return out;
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [byZone, childrenOf, expandedSubs, groupByParent, expandedPlans, addingPlan],
  );
  const togglePlan = (id: string) =>
    setExpandedPlans((cur) => {
      const next = new Set(cur);
      if (next.has(id)) {
        next.delete(id);
      } else {
        next.add(id);
      }
      return next;
    });
  // A head dragged unfolded folds for the flight and unfolds where it lands.
  const planFolded = useRef<string | null>(null);
  const handlePlanDragActive = (id: string | null) => {
    if (id && isPlanRow(id) && expandedPlans.has(id)) {
      planFolded.current = id;
      togglePlan(id);
    } else if (id === null && planFolded.current) {
      // Let go with no drop (Escape, its own place): it unfolds where it is.
      const back = planFolded.current;
      planFolded.current = null;
      setExpandedPlans((cur) => new Set(cur).add(back));
    }
  };

  // The plan shows its first few tasks, counted from the top of the planned
  // band; everything below them, the green band included, is folded behind
  // one arrow (zonefold.ts). Grouped by plan, the heads fold it already.
  const [planOpen, setPlanOpen] = useState(false);
  const planCut = useMemo(
    () =>
      groupByParent
        ? null
        : cutAfter(
            PLAN_ZONES.map((z) => groups.find((g) => g.meta.zone === z)?.cards ?? []),
            PLAN_SHOWN,
            isSubtask,
          ),
    [groups, groupByParent],
  );
  // The first card folded away, which shows through under the arrow.
  const nextCard = useMemo(() => {
    const rows = PLAN_ZONES.map((z) => groups.find((g) => g.meta.zone === z)?.cards ?? []);
    return planCut ? [...rows[planCut.band].slice(planCut.at), ...rows.slice(planCut.band + 1).flat()][0] : undefined;
  }, [groups, planCut]);
  const drawCard = useRef<(card: CardModel) => ReactNode>(() => null);
  const cutOf = useCallback(
    // Folded, the arrow stands at the cut; unfolded, at the very bottom of
    // what it unfolded — the foot of the last band.
    (g: BoardGroup<MeMeta>) =>
      planCut && PLAN_ZONES[planOpen ? PLAN_ZONES.length - 1 : planCut.band] === g.meta.zone
        ? {
            before: planOpen ? null : (g.cards[planCut.at]?.itemId ?? null),
            folded: !planOpen,
            node: (
              <ZoneFold
                open={planOpen}
                below={planCut.below}
                peek={() => nextCard && drawCard.current(nextCard)}
                onToggle={() => setPlanOpen((o) => !o)}
              />
            ),
          }
        : null,
    [planCut, planOpen, nextCard],
  );
  // A band wholly below the cut goes with it.
  const bandFolded = useCallback(
    (zone: ZoneKey) => !!planCut && !planOpen && PLAN_ZONES.indexOf(zone) > planCut.band,
    [planCut, planOpen],
  );

  // Keyboard navigation over the visible day list (zone bands top to bottom):
  // arrows move the selection, Shift+arrows reorder the selected card, Escape
  // deselects. Ignored while typing in an input.
  // A group's head row is not a card: the arrows step over it.
  const flatCards = useMemo(() =>
    groups
      .flatMap((g) => {
        if (bandFolded(g.meta.zone)) {
          return [];
        }
        const cut = cutOf(g);
        const at = cut?.folded ? g.cards.findIndex((c) => c.itemId === cut.before) : -1;
        return at < 0 ? g.cards : g.cards.slice(0, at);
      })
      .filter((c) => !isPlanRow(c.itemId)), [groups, cutOf, bandFolded]);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.isContentEditable)
      ) {
        return;
      }
      if (e.key === "Escape") {
        setSelectedCardId(null);
        return;
      }
      if (e.key !== "ArrowDown" && e.key !== "ArrowUp") {
        return;
      }
      if (flatCards.length === 0) {
        return;
      }
      e.preventDefault();
      const idx = flatCards.findIndex((c) => c.itemId === selectedCardId);
      const dir = e.key === "ArrowDown" ? 1 : -1;
      if (!e.shiftKey) {
        const next =
          idx < 0
            ? dir === 1
              ? 0
              : flatCards.length - 1
            : Math.min(Math.max(idx + dir, 0), flatCards.length - 1);
        setSelectedCardId(flatCards[next].itemId);
        return;
      }
      // Shift+arrow: reorder the selected card past its visible neighbour.
      if (idx < 0) {
        return;
      }
      const swap = idx + dir;
      if (swap < 0 || swap >= flatCards.length) {
        return;
      }
      const card = flatCards[idx];
      const afterId =
        dir === 1
          ? flatCards[swap].itemId
          : swap - 1 >= 0
            ? flatCards[swap - 1].itemId
            : null;
      const order = board.cards
        .map((c) => c.itemId)
        .filter((id) => id !== card.itemId);
      const pos = afterId ? order.indexOf(afterId) + 1 : 0;
      order.splice(pos, 0, card.itemId);
      reorderCards(order);
      void provider.moveCard(card.itemId, afterId).catch((err: unknown) => {
        reload();
        onError(errMessage(err));
      });
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [flatCards, selectedCardId, board, provider, reorderCards, reload, onError]);

  // Persist a card's place in its band, anchored on a neighbour of the band.
  const persistPlace = async (id: string, band: string[], order: string[]) => {
    const at = band.indexOf(id);
    if (at > 0) {
      await provider.moveCard(id, band[at - 1]);
    } else if (at === 0 && band.length > 1) {
      await provider.moveCardBefore(id, band[1]);
    } else {
      await provider.moveCard(id, afterIdFor(order, id));
    }
  };

  // A drop on the grouped board, inside one band as every drag here is: a
  // card takes the plan item of the group it was left nested in
  // (grouping.planDrop), a head row carries its group's cards along.
  const handleGroupedDrop = (r: DropResult<MeMeta>) => {
    const { card, fromMeta, toMeta, groups: g, groupUnder } = r;
    if (!sortableWithin(fromMeta.zone, toMeta.zone)) {
      return;
    }
    const heads = plan.current.heads;
    if (isPlanRow(card.itemId)) {
      const h = heads.get(card.itemId);
      if (!h) {
        return;
      }
      const moving = new Set(h.cards);
      const bands = g.map((x) =>
        x.ids.flatMap((id) => (id === card.itemId ? h.cards : moving.has(id) ? [] : expandRows([id], heads))),
      );
      const order = globalOrderFromGroups(board, bands);
      reorderCards(order);
      if (planFolded.current) {
        planFolded.current = null;
        setExpandedPlans((cur) => new Set(cur).add(card.itemId));
      }
      const band = bands.find((ids) => ids.includes(h.cards[0])) ?? [];
      // ONE request for the whole group (S21): one commit, not a move per card.
      const block = band.filter((id) => moving.has(id));
      provider.moveTogether(block, blockAnchor(band, block, order)).catch((err: unknown) => {
        onError(errMessage(err));
        reload();
      });
      return;
    }
    const pd = planDrop(card, groupUnder, heads);
    if (pd) {
      patchCard(card.itemId, { parent: pd.parent || undefined, lineage: pd.lineage });
    }
    const bands = g.map((x) => expandRows(x.ids, heads));
    const order = globalOrderFromGroups(board, bands);
    reorderCards(order);
    const band = bands.find((ids) => ids.includes(card.itemId)) ?? [];
    void (async () => {
      try {
        if (pd) {
          // The plan item and the place in it: ONE request (S22).
          await provider.moveTo(card.itemId, { ...placeIn(band, card.itemId, order), parent: pd.parent });
        } else {
          await persistPlace(card.itemId, band, order);
        }
        if (pd) {
          reload();
        }
      } catch (err: unknown) {
        onError(errMessage(err));
        reload();
      }
    })();
  };

  // A card dropped on a head's right part joins that plan item.
  const handleGroupedJoin = (card: CardModel, rowId: string) => {
    const pd = planDrop(card, rowId, plan.current.heads);
    if (!pd || isPlanRow(card.itemId)) {
      return;
    }
    patchCard(card.itemId, { parent: pd.parent || undefined, lineage: pd.lineage });
    setExpandedPlans((cur) => new Set(cur).add(rowId));
    void provider
      .patchCard(card.itemId, { parent: pd.parent })
      .then(() => reload())
      .catch((err: unknown) => {
        onError(errMessage(err));
        reload();
      });
  };

  // A head's right part takes a task that may change its plan item, in the
  // same band: not a review card (its place is its task's), not a head.
  const canJoinPlan = (active: CardModel, target: CardModel) => {
    const h = plan.current.heads.get(target.itemId);
    return (
      !!h &&
      !isPlanRow(active.itemId) &&
      !active.reviewOf &&
      h.head.uid !== (parentGroupOf(active)?.uid ?? "") &&
      sortableWithin(active.zone ?? "gray", h.zone)
    );
  };
  // A place among a group's cards takes any task of the same band: the
  // drop changes its plan item where it may (grouping.planDrop — never a
  // review card's) and only reorders it where it may not.
  const canSitInPlan = (active: CardModel, target: CardModel) => {
    const h = plan.current.heads.get(target.itemId);
    return !!h && !isPlanRow(active.itemId) && sortableWithin(active.zone ?? "gray", h.zone);
  };

  // A row of the grouped board: a group's head (with its add-a-task form
  // under it while open), a card nested in a group, or a loose card.
  // A head's avatar menu (Plans): the group's open tasks in this band go to
  // the team picked, each by its own card's reassignment — what a task card's
  // menu offers here (a team; the person is the board's owner). The plan
  // item's owner stays.
  const groupAssign = (ids: readonly string[]): GroupAssign | undefined => {
    if (holdsRecords) {
      return undefined;
    }
    const cards = reassignable(ids.flatMap((id) => board.cards.find((c) => c.itemId === id) ?? []));
    if (cards.length === 0) {
      return undefined;
    }
    const own = new Set(cards.map((c) => c.team ?? ""));
    return {
      teams,
      team: own.size === 1 ? [...own][0] || undefined : undefined,
      onTeam: (t) => cards.forEach((c) => handleSetTeam(c, t)),
    };
  };

  const renderGroupedRow = (card: CardModel): ReactNode => {
    if (isPlanRow(card.itemId)) {
      const h = plan.current.heads.get(card.itemId);
      if (!h) {
        return null;
      }
      const id = card.itemId;
      // The Me board adds in its one band (insertgap.gapsInZone): a task
      // typed under a head of another band would land elsewhere.
      const adds = !holdsRecords && gapsInZone("me", h.zone);
      return (
        <>
          <ParentGroupHead
            head={h.head}
            expanded={expandedPlans.has(id) || addingPlan === id}
            onToggle={() => togglePlan(id)}
            // As its +: the Me board takes work off the day in its one band.
            onRemove={adds ? () => setGroupRemove(id) : undefined}
            onAdd={adds ? () => setAddingPlan(id) : undefined}
            selected={selectedPlan === id}
            // Who else has the plan item selected — or, folded, one of the
            // group's cards (presence.selectedByOf, as a folded parent shows
            // its subtasks').
            selectedBy={selectedByOf(
              presence,
              { itemId: h.head.uid || "\u0000" },
              {
                children: () => h.cards.map((itemId) => ({ itemId })),
                open: () => expandedPlans.has(id) || addingPlan === id,
              },
              me,
            )}
            onPress={() => {
              // As on a card (S15): the first click selects, the second opens.
              if (selectedPlan === id) {
                // Ungrouped stands for no plan item: nothing to open.
                if (h.head.uid) {
                  onOpenPlan?.(h.head.uid);
                }
                return;
              }
              setSelectedPlan(id);
              setSelectedCardId(null);
            }}
            assign={groupAssign(h.cards)}
            reviewPrefix
            avatars={avatars}
            names={names}
          />
          {addingPlan === id && (
            <div className="group-add" onPointerDown={(e) => e.stopPropagation()}>
              <AddCard
                autoOpen
                placeholder={`Add a task to ${h.head.title}…`}
                onCreate={(title) =>
                  handleCreate(h.zone, title, h.team ?? null, null, h.head.uid ? { parent: h.head.uid, lineage: h.lineage } : undefined)
                }
                onClosed={() => {
                  setAddingPlan(null);
                  setExpandedPlans((cur) => new Set(cur).add(id));
                }}
              />
            </div>
          )}
        </>
      );
    }
    return plan.current.parent.has(card.itemId) ? (
      <div className="group-member">{renderMeCard(card)}</div>
    ) : (
      renderMeCard(card)
    );
  };

  const handleDrop = ({ card, fromMeta, toMeta, groups: g, groupUnder }: DropResult<MeMeta>) => {
    // A drag here reorders work inside a zone and does not move it between
    // zones: the zone is the lead's statement of how the work was planned,
    // and a person ordering their own day must not rewrite it. Grouping is
    // no exception — canGroup refuses it across zones for the same reason,
    // so a cross-zone drop reaching here is one to drop on the floor.
    if (!sortableWithin(fromMeta.zone, toMeta.zone)) {
      return;
    }
    // The board committed exactly what the placeholder previewed: groupUnder
    // is the already-validated parent to nest under (null = standalone).
    const parentTo = groupUnder;
    // Judged against the parent AS A TASK: a standalone drop of a task under
    // an epic is no change, not an unlinking from the epic.
    const parentChanged = (subtaskParent(card) ?? "") !== (parentTo ?? "");

    // 1) Optimistic local state first.
    const optimistic: Partial<CardModel> = {};
    const patch: CardPatch = {};
    if (parentChanged) {
      optimistic.parent = parentTo ?? undefined;
      patch.parent = parentTo ?? "";
      if (parentTo) {
        setExpandedSubs((cur) => new Set(cur).add(parentTo as string));
      }
    }
    if (!parentTo && (card.zone ?? "gray") !== toMeta.zone) {
      optimistic.zone = toMeta.zone;
      patch.zone = toMeta.zone;
    }
    if (Object.keys(optimistic).length > 0) {
      patchCard(card.itemId, optimistic);
    }
    const order = globalOrderFromGroups(
      board,
      g.map((x) => x.ids),
    );
    reorderCards(order);

    // 2) Persist in the background; revert via reload() on any error. The
    // move anchors on a neighbour from the card's OWN group: the flattened
    // cross-group order is a view artefact, and a card landing first in its
    // group would otherwise anchor on another group's tail — a card whose
    // global position may be past the visible neighbour below.
    const entryIds = g.find((x) => x.ids.includes(card.itemId))?.ids ?? [];
    const place = placeIn(entryIds, card.itemId, order);
    void (async () => {
      try {
        if (Object.keys(patch).length === 1 && patch.parent !== undefined) {
          // A new parent and the place under it: ONE request, one commit
          // (S22) — never a parent written and its place lost.
          await provider.moveTo(card.itemId, { ...place, parent: patch.parent });
        } else {
          // With the cell's person or band as well, the PATCH keeps its
          // order (the parent, then the people — S8), and the move follows.
          if (Object.keys(patch).length > 0) {
            await provider.patchCard(card.itemId, patch);
          }
          await ("before" in place
            ? provider.moveCardBefore(card.itemId, place.before)
            : provider.moveCard(card.itemId, place.after));
        }
        if (parentChanged) {
          reload();
        }
      } catch (err: unknown) {
        onError(errMessage(err));
        reload();
      }
    })();
  };

  // The card is scheduled for the viewed day as a one-day range; the server
  // joins the team's current sprint (recording a first sprint when the team
  // has none yet — reload picks the new pointer up in that case).
  // The gap whose insert "+" is open, as "<band key>:<gap>" (InsertGap).
  const [inserting, setInserting] = useState<string | null>(null);
  const handleCreate = (
    zone: ZoneKey,
    title: string,
    team?: string | null,
    anchor: Anchor = null,
    // Typed in under a group head: the task is born inside its plan item.
    plan?: { parent: string; lineage: LineageRef[] },
  ) => {
    const tempId = `tmp-${new Date().toISOString()}`;
    const sprint = currentSprint(board, team ?? null);
    const firstSprint = sprint === null;
    const optimistic: CardModel = {
      itemId: tempId,
      // A bare GitHub reference reads as its readable label at once; the
      // server's background resolve renames it to the real title shortly.
      title: optimisticTitle(title),
      assignees: viewMe ? [viewMe] : [],
      zone,
      day: selectedDate,
      startDate: selectedDate,
      // Creating on a future day (the date picker walked forward) joins no
      // sprint — the carry-over reaching that day adopts the card
      // (mirrors boardservice.CreateCard).
      sprintStart:
        selectedDate > todayIso() ? undefined : (sprint ?? selectedDate),
      team: team ?? undefined,
      createdAt: new Date().toISOString(),
      description: "",
      notes: [],
      ...(plan ? { parent: plan.parent, lineage: plan.lineage } : {}),
    };
    // Typed in under the Team filter with a team picked outside it: kept
    // shown until the filter changes, rather than gone the moment it is made.
    if (filtering) {
      keep(tempId);
    }
    addCard(optimistic);
    // Typed into a gap: shown there at once, and the create names the place
    // (after / before) so the server puts it there in the same request.
    if (anchor) {
      reorderCards((cur) => insertedOrder(cur, tempId, anchor));
    }
    const creating = provider.createCard({
      title,
      zone,
      day: selectedDate,
      start: selectedDate,
      assigneeLogin: viewMe || null,
      team: team ?? null,
      parent: plan?.parent ?? null,
      after: anchor && "after" in anchor ? anchor.after : null,
      before: anchor && "before" in anchor ? anchor.before : null,
    });
    registerPendingCard(
      tempId,
      creating.then((c) => c.itemId),
    );
    void creating
      .then((card) => {
        if (consumePendingCancel(tempId)) {
          removeCard(tempId);
          // Deleted while the create was in flight: drop the server twin.
          void provider.deleteCard(card.itemId).catch(() => undefined);
          return;
        }
        // Swap in place: append-on-ack would reshuffle a quick burst of adds.
        if (filtering) {
          keep(card.itemId);
        }
        replaceCard(tempId, card);
        migrateCardId(tempId, card.itemId);
        if (firstSprint) {
          reload();
        }
      })
      .catch((err: unknown) => {
        consumePendingCancel(tempId);
        removeCard(tempId);
        onError(errMessage(err));
      });
  };

  const handleAddNote = (text: string) => {
    if (!selectedCard) {
      return;
    }
    const optimistic: Note = {
      id: `tmp-${new Date().toISOString()}`,
      body: text,
      createdAt: new Date().toISOString(),
      author: viewMe || undefined,
      source: "draft",
    };
    const uid = selectedCard.itemId;
    // Functional updates: rapid Enter-Enter-Enter adds must each build on the
    // card's CURRENT notes, not on this render's stale copy. The server's
    // response list is merged the same way — it may predate optimistic notes
    // added after this request left, and must not wipe them. Both stores get
    // the change: the day feed always (it is what the panel renders), the
    // card's own log only when it is loaded (writing into an unloaded one
    // would mark it loaded).
    patchCard(uid, (c) => (c.notes === undefined ? {} : { notes: [...c.notes, optimistic] }));
    patchDayNotes(uid, (ns) => [...ns, optimistic]);
    void provider
      .addNote(uid, text)
      .then((notes) => {
        patchCard(uid, (c) => {
          if (c.notes === undefined) {
            return {};
          }
          const merged = mergeNotes(notes, c.notes);
          return sameNotes(c.notes, merged) ? {} : { notes: merged };
        });
        // The ack carries the card's full note list; the feed's date filter
        // trims it to the day, so it doubles as the refresh.
        patchDayNotes(uid, (ns) => mergeNotes(notes, ns));
      })
      .catch((err: unknown) => {
        // The note was refused: it must not keep showing (a tmp- note would
        // survive every merge).
        patchDayNotes(uid, (ns) => ns.filter((n) => n.id !== optimistic.id));
        patchCard(uid, (c) =>
          c.notes === undefined
            ? {}
            : { notes: c.notes.filter((n) => n.id !== optimistic.id) },
        );
        fail(err);
      });
  };

  const handleEditNote = (note: Note, card: CardModel, text: string) => {
    patchCard(card.itemId, (c) =>
      c.notes === undefined
        ? {}
        : { notes: c.notes.map((n) => (n.id === note.id ? { ...n, body: text } : n)) },
    );
    patchDayNotes(card.itemId, (ns) =>
      ns.map((n) => (n.id === note.id ? { ...n, body: text } : n)),
    );
    void provider
      .editNote(card.itemId, note.id, text)
      .then((notes) => {
        patchCard(card.itemId, (c) => {
          if (c.notes === undefined) {
            return {};
          }
          const merged = mergeNotes(notes, c.notes);
          return sameNotes(c.notes, merged) ? {} : { notes: merged };
        });
        patchDayNotes(card.itemId, (ns) => mergeNotes(notes, ns));
      })
      .catch((err: unknown) => {
        refreshDayLog(card.itemId);
        fail(err);
      });
  };

  const handleDeleteNote = (note: Note, card: CardModel) => {
    patchCard(card.itemId, (c) =>
      c.notes === undefined ? {} : { notes: c.notes.filter((n) => n.id !== note.id) },
    );
    patchDayNotes(card.itemId, (ns) => ns.filter((n) => n.id !== note.id));
    void provider
      .deleteNote(card.itemId, note.id)
      .then((notes) => {
        patchCard(card.itemId, (c) => {
          if (c.notes === undefined) {
            return {};
          }
          const merged = mergeNotes(notes, c.notes);
          return sameNotes(c.notes, merged) ? {} : { notes: merged };
        });
        patchDayNotes(card.itemId, (ns) => mergeNotes(notes, ns));
      })
      .catch((err: unknown) => {
        refreshDayLog(card.itemId);
        fail(err);
      });
  };

  // Saves the Card pane's in-place description edit. The description
  // live-syncs with the linked counterpart (original <-> review card)
  // server-side; mirror it locally, since our own watch echo is suppressed
  // (same as CardDetail's save).
  const handleSetDescription = (card: CardModel, text: string) => {
    const counterpart = board.cards.find((c) =>
      card.reviewOf ? c.itemId === card.reviewOf : c.reviewOf === card.itemId,
    );
    // linkRefs are derived from the OLD body server-side; dropping them lets
    // the row fall back to parsing the new text, so the links icon follows
    // the edit instead of waiting for the next re-list.
    patchCard(card.itemId, { description: text, linkRefs: undefined });
    if (counterpart) {
      patchCard(counterpart.itemId, { description: text, linkRefs: undefined });
    }
    void provider
      .patchCard(card.itemId, { description: text })
      .catch((err: unknown) => {
        patchCard(card.itemId, {
          description: card.description,
          linkRefs: card.linkRefs,
        });
        if (counterpart) {
          patchCard(counterpart.itemId, {
            description: counterpart.description,
            linkRefs: counterpart.linkRefs,
          });
        }
        fail(err);
      });
  };

  // renderMeCard is the zone-band card used both for top-level rows and for
  // subtask rows (a subtask works exactly like any card).
  const renderMeCard = (card: CardModel): ReactNode => (
    <Card
      card={card}
      record={!!card.asOf}
      onLoadLinks={loadCardLinks}
      selected={card.itemId === selectedCardId}
      selectedBy={selectedByOf(
        presence,
        card,
        isSubtask(card) ? undefined : { children: (id) => childrenOf.get(id) ?? [], open: subsOpen },
        me,
      )}
      onSelect={(c) => setSelectedCardId(c.itemId)}
      onProgress={handleProgress}
      onDelete={handleDelete}
      placements={placementsFor(card)}
      // The board puts every question this × raises, and names the act it is
      // about to do, so the card's own anonymous "Delete?" never stands in
      // front of one.
      boardAsks
      // The refuse stage is offered only on a card that is ON this person:
      // the board also draws PARENTS whose subtask is theirs, and the stage
      // is not theirs to set on those (the server refuses it).
      mine={!viewAs && mayRefuse(card, viewMe ?? undefined)}
      // The × removes only what this person created themselves: work
      // somebody else planned for them is not theirs to take off the board.
      // Their answer to it is the refused stage, which leaves the card
      // standing where the lead can see it. A subtask is a piece of its
      // parent.
      //
      // Judged by the REAL reader, never by the person they are looking AS
      // (meboard.mayRemove): the server judges an × by who is making it, and
      // impersonation never reaches the wire, so a lead viewing as somebody
      // was offered an × that answered 403. Same seat rule as the refuse
      // stage one line up.
      deletable={mayRemove(card, me ?? undefined, !!viewAs)}
      onStage={handleStage}
      onInProgress={handleInProgress}
      onOpen={onOpen}
      teams={teams}
      people={people}
      reviewers={reviewerCandidates(people, board.domains, card.domain)}
      avatars={avatars}
      names={names}
      domainBadge={cardDomainBadge(board.domains, card.domain)}
      onSetTeam={handleSetTeam}
      hasLinkedReview={reviewedItemIds.has(card.itemId)}
      counterpartAssignees={counterpartAssigneesFor(card)}
      onSetReviewAssignee={handleSetReviewAssignee}
      asOf={selectedDate}
      subCount={groupByParent ? 0 : (childrenOf.get(card.itemId) ?? []).length}
      expanded={subsOpen(card.itemId)}
      onToggleExpand={(c) => toggleSubs(c.itemId)}
      onAddSubtask={(c) => {
        setExpandedSubs((cur) => new Set(cur).add(c.itemId));
        setAddingSub(c.itemId);
      }}
    />
  );
  drawCard.current = renderMeCard;

  // The inline add-subtask form (the + flow), indented like a subtask row.
  const subtaskAddForm = (parent: CardModel): ReactNode => (
    <div className="subtask-add" onPointerDown={(e) => e.stopPropagation()}>
      <AddCard
        hidden={holdsRecords}
        autoOpen
        placeholder="Add a subtask…"
        onCreate={(title) => handleCreateSubtask(parent, title)}
        onClosed={() => setAddingSub(null)}
      />
    </div>
  );

  // Wraps a rendered card: subtask rows are indented under their parent, and
  // the add-subtask form (the + flow) hangs after the LAST subtask row — or
  // right under the parent while it has none visible yet.
  const withSubs = (card: CardModel, node: ReactNode): ReactNode => {
    const under = subtaskParent(card);
    if (under) {
      const wrapped = <div className="subtask-indent">{node}</div>;
      const subs = childrenOf.get(under) ?? [];
      const parent = cardsById.get(under);
      if (
        addingSub === under &&
        parent &&
        subs[subs.length - 1]?.itemId === card.itemId
      ) {
        return (
          <>
            {wrapped}
            {subtaskAddForm(parent)}
          </>
        );
      }
      return wrapped;
    }
    if (
      addingSub !== card.itemId ||
      (subsOpen(card.itemId) && (childrenOf.get(card.itemId) ?? []).length > 0)
    ) {
      return node;
    }
    return (
      <>
        {node}
        {subtaskAddForm(card)}
      </>
    );
  };

  return (
    <div className="me">
      {/* The day the board is looking at is chosen in the app's toolbar
          (DayNav): it is the app's state, and one control for it keeps the
          boards from disagreeing about the same day. */}
      <div className="board-toolbar">
        {/* The Me board manages no roster (no Manage here) and has no
            Customer filter: a customer chosen on the Team board or the
            Backlog hides nothing here (O12). */}
        <FilterSelect
          label="Team"
          anyLabel="all"
          options={teamOptions(teams)}
          selected={teamFilter ?? []}
          onChange={(next) => onSetFilter(next.length ? next : null)}
          title="Show only these teams' work"
        />
        {hiddenCount > 0 && (
          <button
            type="button"
            className="btn filter-hidden-btn"
            title="The Team filter hides these of your cards for this day — show everything"
            onClick={() => onSetFilter(null)}
          >
            {moreTasksLabel(hiddenCount)}
          </button>
        )}
        <ViewToggle
          on={focus}
          onToggle={() => setFocus((v) => !v)}
          title={
            focus
              ? "Showing only cards you can work on now — click to show all"
              : "Show only cards you can work on now (hide locked / on-review / done)"
          }
        >
          <svg width="15" height="15" viewBox="-351 153 256 256" fill="currentColor" aria-hidden="true">
            <circle cx="-222.3" cy="188.5" r="31.1" />
            <path d="M-106.6,332.4c-0.4-0.6-0.9-1.1-1.4-1.6l-35.3-32.8l-22.8-49c-6.2-12.5-15.2-20.3-28.6-20.3h-57.5c-13.5,0-22.4,7.8-28.6,20.3l-22.8,49l-35.3,32.8c-0.5,0.5-1,1.1-1.4,1.6c-3.6,3.1-5.9,7.7-5.9,12.8c0,9.3,7.6,16.9,16.9,16.9c5.5,0,10.3-2.6,13.4-6.7c0.3-0.2,0.6-0.5,0.8-0.7l37.4-34.8c1.4-1.4,2.5-3,3.3-4.8l11.9-25.5l-0.6,45l-52.2,28.4c-9.5,5.2-14,16.4-10.6,26.7c3.4,10.3,13.6,16.7,24.3,15.2l78.1-20.2l78.1,20.2c10.7,1.5,21-4.9,24.3-15.2c3.4-10.3-1.1-21.5-10.6-26.7l-52.2-28.5l-0.6-45l11.9,25.5c0.8,1.8,2,3.4,3.3,4.8l37.4,34.8c0.3,0.3,0.5,0.5,0.8,0.7c3.1,4,7.9,6.7,13.4,6.7c9.3,0,16.9-7.6,16.9-16.9C-100.7,340-103,335.5-106.6,332.4z" />
          </svg>
        </ViewToggle>

        <FoldControls
          expandTitle={groupByParent ? "Unfold every plan group" : "Unfold every task's subtasks"}
          collapseTitle={groupByParent ? "Fold every plan group" : "Fold every task's subtasks"}
          onExpand={() =>
            groupByParent
              ? setExpandedPlans(new Set(plan.current.heads.keys()))
              : setExpandedSubs(new Set(childrenOf.keys()))
          }
          onCollapse={() => (groupByParent ? setExpandedPlans(new Set()) : setExpandedSubs(new Set()))}
        />
        <div className="field field-inline impersonate" ref={impRef}>
          <button
            type="button"
            className={`btn${impersonated ? " impersonate-active" : ""}`}
            onClick={() => setImpOpen((o) => !o)}
            title="View the board as another person"
          >
            {impersonated
              ? `👁 ${displayName(impersonated, names)}`
              : "View as ▾"}
          </button>
          {impersonated && (
            <button
              type="button"
              className="impersonate-reset"
              onClick={() => setImpersonated(null)}
              title="Back to me"
            >
              ×
            </button>
          )}
          <Dropdown
            open={impOpen}
            anchorRef={impRef}
            onClose={() => setImpOpen(false)}
            className="card-stage-menu"
          >
            {impersonated && (
              <button
                type="button"
                className="card-stage-item card-stage-clear"
                onClick={() => {
                  setImpersonated(null);
                  setImpOpen(false);
                }}
              >
                ← Back to me
              </button>
            )}
            {others.map((p) => (
              <button
                key={p}
                type="button"
                className="card-stage-item"
                onClick={() => {
                  setImpersonated(p);
                  setImpOpen(false);
                }}
              >
                <Avatar login={p} avatars={avatars} names={names} draggable={false} />
                {displayName(p, names)}
              </button>
            ))}
            {others.length === 0 && (
              <div className="sprint-empty">No other people with cards</div>
            )}
          </Dropdown>
        </div>
      </div>

      <div className="me-panes">
        <div className="me-left">
          <div className="me-boards">
          <div className="me-zones">
            <SortableBoard<MeMeta>
              groups={groups}
              cutOf={cutOf}
              // A card of a team that has moved past this day is a record
              // and does not move; the rest of the board is live work (the
              // provider draws the same line — see frozenProvider).
              isRecord={(c) => !!c.asOf}
              hasSubtasks={(c) => !groupByParent && (childrenOf.get(c.itemId) ?? []).length > 0}
              onDrop={groupByParent ? handleGroupedDrop : handleDrop}
              onGroupDrop={groupByParent ? handleGroupedJoin : handleGroup}
              onDragActiveCard={groupByParent ? handlePlanDragActive : handleDragActive}
              canGroup={groupByParent ? canJoinPlan : canGroup}
              canNest={groupByParent ? canSitInPlan : canGroup}
              parentOf={groupByParent ? (c) => plan.current.parent.get(c.itemId) : undefined}
              // A drag reorders inside a zone and does not carry work into
              // another: the zone is the lead's statement of how the work
              // was planned (meboard.sortableWithin). Asked here so the
              // placeholder never opens a gap the drop would refuse.
              canMoveTo={(_c, from, to) => sortableWithin(from.zone, to.zone)}
              renderCard={(card) => (groupByParent ? renderGroupedRow(card) : withSubs(card, renderMeCard(card)))}
              renderGap={(group, at) => {
                // The insert "+" in the gaps of the ONE band the Me board adds
                // in, the unplanned one (insertgap.gapsInZone): the card
                // typed there is the reader's, in that band, right there.
                // Grouped, the "+" of a head adds inside a plan item instead.
                if (groupByParent || holdsRecords || !gapsInZone("me", group.meta.zone) || !cellGaps(group.cards).includes(at)) {
                  return null;
                }
                const key = `${group.key}:${at}`;
                return (
                  <InsertGap
                    key={`gap-${at}`}
                    at={at}
                    open={inserting === key}
                    empty={group.cards.length === 0}
                    onOpen={() => setInserting(key)}
                  >
                    <AddCard
                      autoOpen
                      forcedTeam={teamFilter?.length === 1 ? teamFilter[0] || null : undefined}
                      teams={teams}
                      onCreate={(title, team) =>
                        handleCreate(group.meta.zone, title, team, gapAnchor(group.cards.map((c) => c.itemId), at))
                      }
                      onClosed={() => setInserting(null)}
                    />
                  </InsertGap>
                );
              }}
              renderGroup={(group, body, { isOver, dropRef }) => {
                if (bandFolded(group.meta.zone)) {
                  return null;
                }
                const def = ZONES[group.meta.zone];
                return (
                  <section
                    key={group.key}
                    ref={dropRef as Ref<HTMLElement>}
                    className={`zone-area${isOver ? " zone-area-dragover" : ""}`}
                    style={
                      {
                        background: def.background,
                        borderLeftColor: def.accent,
                        "--zone-accent": def.accent,
                      } as CSSProperties
                    }
                  >
                    <span className="zone-spine">{def.spine}</span>
                    <div className="zone-cards">{body}</div>
                  </section>
                );
              }}
            />
          </div>
          </div>
        </div>

        <NotesPanel
          selectedDate={selectedDate}
          notes={dayNotes}
          events={dayEvents}
          cardOrder={noteCardOrder}
          selectedCard={selectedCard}
          onSelectCard={(c) => setSelectedCardId(c.itemId)}
          onAddNote={handleAddNote}
          onEditNote={handleEditNote}
          onDeleteNote={handleDeleteNote}
          onSetDescription={handleSetDescription}
          collapsed={notesCollapsed}
          onToggleCollapse={toggleNotesCollapsed}
        />
      </div>
      <div className="me-day-progress" title={`${dayProgress}% done today`}>
        <div
          className="me-day-progress-fill"
          style={{ width: `${dayProgress}%` }}
        />
      </div>
      <div className="me-day-stats">
        <span className="me-day-stat">
          total: {dayStats.total.done}/{dayStats.total.total}
        </span>
        <span className="me-day-stat">
          urgent: {dayStats.red.done}/{dayStats.red.total}
        </span>
        <span className="me-day-stat">
          unplanned: {dayStats.yellow.done}/{dayStats.yellow.total}
        </span>
        <span className="me-day-stat">
          planned: {dayStats.gray.done}/{dayStats.gray.total}
        </span>
        <span className="me-day-stat">
          nice to have: {dayStats.green.done}/{dayStats.green.total}
        </span>
        <button
          type="button"
          className="connect-link"
          onClick={() => setConnectOpen(true)}
        >
          MCP / API
        </button>
      </div>
      {connectOpen && (
        <ConnectDialog onClose={() => setConnectOpen(false)} connectHint={connectHint} />
      )}
      {groupRemove && plan.current.heads.get(groupRemove) && (() => {
        const h = plan.current.heads.get(groupRemove)!;
        const choicesOf = choicesFor;
        const cards = h.cards.flatMap((id) => board.cards.filter((c) => c.itemId === id));
        // Each open card goes by its own backlog answer, the one its ×
        // offers; the finished ones (and any with no such answer) stay.
        // On this board only what the person may take off it: the card's own
        // × (mayRemove — the seat rule the server holds the Me board to).
        const sending = cards.filter(
          (c) => !isComplete(c) && mayRemove(c, me ?? undefined, !!viewAs) && choicesOf(c).includes("backlog"),
        );
        return (
          <GroupBacklogDialog
            title={h.head.title}
            sending={sending.length}
            staying={cards.length - sending.length}
            onClose={() => setGroupRemove(null)}
            onSubmit={() => sending.forEach((c) => handleDelete(c, "backlog"))}
          />
        );
      })()}
      {removeChoice && (
        <RemoveChoiceDialog
          title={removeChoice.title}
          review={!!removeChoice.reviewOf}
          reviewing={board.cards.find((c) => c.itemId === removeChoice.reviewOf)?.title}
          progress={removeChoice.progress ?? 0}
          choices={choicesFor(removeChoice)}
          subtasks={(childrenOf.get(removeChoice.itemId) ?? []).length}
          onClose={() => setRemoveChoice(null)}
          onSubmit={(choice) => handleDelete(removeChoice, choice)}
        />
      )}
    </div>
  );
}
