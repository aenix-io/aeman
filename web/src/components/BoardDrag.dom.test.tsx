// @vitest-environment happy-dom
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { RELEASE_WAIT } from "../dragdrop";
import { SortableBoard, type BoardGroup } from "./SortableBoard";
import { MeBoard } from "./MeBoard";
import type { Board, Card, Provider } from "../providers/types";
import { todayIso } from "../date";
import { cutAfter } from "../zonefold";
import { ZONES } from "../zones";

// The Me and Team boards' drag driven the way a person drives it: pointer
// events on the drawn rows (S22). The page has no layout here, so every
// group is laid out 1000px apart down the page and its rows 50px apart
// (40px tall, 500px wide) — enough for the drag to read where it is.

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const GROUP_GAP = 1000;
const ROW = 50;
const rectOf = (el: Element): DOMRect => {
  const box = (top: number, height: number, left = 0, width = 500) =>
    ({ top, bottom: top + height, left, right: left + width, width, height, x: left, y: top, toJSON: () => ({}) }) as DOMRect;
  const groups = [...document.querySelectorAll("[data-drag-group-box]")];
  const g = groups.indexOf(el);
  if (g >= 0) {
    return box(g * GROUP_GAP, GROUP_GAP - 100);
  }
  const row = (el as HTMLElement).dataset?.dragRow;
  if (row !== undefined) {
    if ((el as HTMLElement).classList.contains("drag-row-lifted")) {
      return box(0, 0);
    }
    const key = (el as HTMLElement).dataset.dragGroup;
    const owner = groups.findIndex((x) => x.getAttribute("data-drag-group-box") === key);
    const rows = [...document.querySelectorAll(`[data-drag-group="${key}"]`)].filter(
      (r) => !r.classList.contains("drag-row-lifted"),
    );
    return box(owner * GROUP_GAP + 10 + rows.indexOf(el) * ROW, 40);
  }
  return box(0, 0);
};

let root: Root | null = null;
let host: HTMLElement;
beforeEach(() => {
  // A window tall enough to show every group: a group out of sight is no target.
  Object.defineProperty(window, "innerHeight", { value: 8000, configurable: true });
  Object.defineProperty(window, "innerWidth", { value: 2000, configurable: true });
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
    return rectOf(this);
  });
  host = document.createElement("div");
  document.body.appendChild(host);
});
afterEach(() => {
  act(() => root?.unmount());
  root = null;
  host.remove();
  document.body.className = "";
  vi.restoreAllMocks();
});

const draw = (node: ReactNode) => {
  act(() => {
    root ??= createRoot(host);
    root.render(node);
  });
};

const pointer = (type: string, x: number, y: number, buttons = 1) =>
  new PointerEvent(type, { bubbles: true, cancelable: true, clientX: x, clientY: y, button: 0, buttons });

/** The middle of a drawn row, at `across` of its width. */
const at = (id: string, down = 0.5, across = 0.2) => {
  const r = document.querySelector(`[data-drag-row="${id}"]`)!.getBoundingClientRect();
  return { x: r.left + r.width * across, y: r.top + r.height * down };
};

const press = (id: string) => {
  const p = at(id);
  act(() => {
    document.querySelector(`[data-drag-row="${id}"]`)!.dispatchEvent(pointer("pointerdown", p.x, p.y));
  });
  return p;
};
const moveTo = (x: number, y: number, buttons = 1) =>
  act(() => {
    window.dispatchEvent(pointer("pointermove", x, y, buttons));
  });
const release = (x: number, y: number) =>
  act(() => {
    window.dispatchEvent(pointer("pointerup", x, y, 0));
  });

const card = (itemId: string, over: Partial<Card> = {}): Card =>
  ({ itemId, title: itemId, assignees: ["bob"], progress: 0, ...over }) as Card;

type Meta = { key: string };
const groupsOf = (spec: Record<string, Card[]>): BoardGroup<Meta>[] =>
  Object.entries(spec).map(([key, cards]) => ({ key, meta: { key }, cards }));

const Plain = ({ groups, onDrop, onGroupDrop }: { groups: BoardGroup<Meta>[]; onDrop: () => void; onGroupDrop?: () => void }) => (
  <SortableBoard<Meta>
    groups={groups}
    onDrop={onDrop}
    onGroupDrop={onGroupDrop}
    renderCard={(c) => <div className="card">{c.title}</div>}
    renderGroup={(g, body, { dropRef }) => (
      <section key={g.key} data-drag-group-box={g.key} ref={dropRef as never}>
        {body}
      </section>
    )}
  />
);

describe("a drag on the day boards, driven by the pointer", () => {
  it("drops a card where the landing card stood", () => {
    const onDrop = vi.fn();
    draw(<Plain groups={groupsOf({ z: [card("a"), card("b"), card("c")] })} onDrop={onDrop} />);
    press("a");
    moveTo(20, 30);
    const c = at("c", 0.9);
    moveTo(c.x, c.y);
    expect(document.querySelector("[data-drag-ghost]")).not.toBeNull();
    release(c.x, c.y);
    expect(onDrop).toHaveBeenCalledOnce();
    expect(onDrop.mock.calls[0][0].groups[0].ids).toEqual(["b", "c", "a"]);
    expect(document.body.classList.contains("board-dragging")).toBe(false);
  });

  // Reported 2026-12-25: a quick drag on a busy page went back with nothing
  // written. The whole gesture was over before the page drew the lift, and
  // the places were measured only then.
  it("drops a card flung faster than the page draws", () => {
    const onDrop = vi.fn();
    draw(<Plain groups={groupsOf({ y: [card("a"), card("b")], z: [card("c")] })} onDrop={onDrop} />);
    const from = at("a");
    const to = at("c", 0.1);
    act(() => {
      document.querySelector('[data-drag-row="a"]')!.dispatchEvent(pointer("pointerdown", from.x, from.y));
      window.dispatchEvent(pointer("pointermove", to.x, to.y));
      window.dispatchEvent(pointer("pointerup", to.x, to.y, 0));
    });
    expect(onDrop).toHaveBeenCalledOnce();
    expect(onDrop.mock.calls[0][0].groups.map((g: { ids: string[] }) => g.ids)).toEqual([["b"], ["a", "c"]]);
    expect(document.body.classList.contains("board-dragging")).toBe(false);
  });

  // Reported on the live board (2026-12-14): a card lifted and not moved yet
  // vanished — taken out of the list with no landing card drawn anywhere.
  // Where no drop would happen (not moved yet, its own place, a place it may
  // not go), the landing card stands at the card's own place: let go there,
  // it comes back to it, as on the Backlog.
  it("shows the landing card at the card's own place as soon as it is lifted, and drops nothing there", () => {
    const onDrop = vi.fn();
    draw(<Plain groups={groupsOf({ z: [card("a"), card("b"), card("c")] })} onDrop={onDrop} />);
    // Taken by its top: once it is out of the list, the pointer stands over
    // the top of the next card — the card's own place, where no drop happens.
    const p = at("b", 0.2);
    act(() => {
      document.querySelector('[data-drag-row="b"]')!.dispatchEvent(pointer("pointerdown", p.x, p.y));
    });
    moveTo(p.x + 6, p.y);
    const ghost = document.querySelector("[data-drag-ghost]");
    expect(ghost).not.toBeNull();
    const rowA = document.querySelector('[data-drag-row="a"]')!;
    const rowC = document.querySelector('[data-drag-row="c"]')!;
    expect(rowA.compareDocumentPosition(ghost!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(ghost!.compareDocumentPosition(rowC) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    release(p.x + 6, p.y);
    expect(onDrop).not.toHaveBeenCalled();
  });

  it("leaves nothing running when the board goes away between the press and the drag", () => {
    const onDrop = vi.fn();
    draw(<Plain groups={groupsOf({ z: [card("a"), card("b")] })} onDrop={onDrop} />);
    press("a");
    act(() => root!.unmount());
    root = null;
    moveTo(20, 200);
    expect(document.body.classList.contains("board-dragging")).toBe(false);
    release(20, 200);
    expect(onDrop).not.toHaveBeenCalled();
  });

  it("lets go of a card that a watch frame removed mid-drag, and drops nothing", () => {
    const onDrop = vi.fn();
    draw(<Plain groups={groupsOf({ z: [card("a"), card("b"), card("c")] })} onDrop={onDrop} />);
    press("a");
    moveTo(20, 30);
    draw(<Plain groups={groupsOf({ z: [card("b"), card("c")] })} onDrop={onDrop} />);
    expect(document.body.classList.contains("board-dragging")).toBe(false);
    const c = at("c", 0.9);
    moveTo(c.x, c.y);
    release(c.x, c.y);
    expect(onDrop).not.toHaveBeenCalled();
  });

  it("lets go of a card a watch frame moved to another group mid-drag", () => {
    const onDrop = vi.fn();
    draw(<Plain groups={groupsOf({ z: [card("a"), card("b")], y: [card("d")] })} onDrop={onDrop} />);
    press("a");
    moveTo(20, 30);
    draw(<Plain groups={groupsOf({ z: [card("b")], y: [card("a"), card("d")] })} onDrop={onDrop} />);
    expect(document.body.classList.contains("board-dragging")).toBe(false);
    release(20, 80);
    expect(onDrop).not.toHaveBeenCalled();
  });

  it("drops the card as it is NOW, not as it was lifted", () => {
    const onDrop = vi.fn();
    draw(<Plain groups={groupsOf({ z: [card("a"), card("b"), card("c")] })} onDrop={onDrop} />);
    press("a");
    moveTo(20, 30);
    draw(<Plain groups={groupsOf({ z: [card("a", { title: "renamed" }), card("b"), card("c")] })} onDrop={onDrop} />);
    const c = at("c", 0.9);
    moveTo(c.x, c.y);
    release(c.x, c.y);
    expect(onDrop.mock.calls[0][0].card.title).toBe("renamed");
  });

  it("is cancelled by Escape, which reaches nothing else on the page", () => {
    const onDrop = vi.fn();
    const elsewhere = vi.fn();
    document.addEventListener("keydown", elsewhere);
    draw(<Plain groups={groupsOf({ z: [card("a"), card("b"), card("c")] })} onDrop={onDrop} />);
    press("a");
    moveTo(20, 30);
    act(() => {
      document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    });
    document.removeEventListener("keydown", elsewhere);
    expect(elsewhere).not.toHaveBeenCalled();
    expect(document.body.classList.contains("board-dragging")).toBe(false);
    release(20, 140);
    expect(onDrop).not.toHaveBeenCalled();
  });

  it("is cancelled when the button was let go outside the window: a move with no button held and no release after it", () => {
    const onDrop = vi.fn();
    draw(<Plain groups={groupsOf({ z: [card("a"), card("b"), card("c")] })} onDrop={onDrop} />);
    vi.useFakeTimers();
    try {
      press("a");
      moveTo(20, 30);
      moveTo(20, 140, 0);
      act(() => void vi.advanceTimersByTime(RELEASE_WAIT));
    } finally {
      vi.useRealTimers();
    }
    expect(document.body.classList.contains("board-dragging")).toBe(false);
    release(20, 140);
    expect(onDrop).not.toHaveBeenCalled();
  });

  // The drags that went back on the live board (2026-12-25): Firefox said
  // "no button held" in a move of its own ahead of the release.
  it("drops the card when a move with no button held comes ahead of the release", () => {
    const onDrop = vi.fn();
    draw(<Plain groups={groupsOf({ y: [card("a"), card("b")], z: [card("c")] })} onDrop={onDrop} />);
    const from = at("a");
    press("a");
    moveTo(from.x, from.y + 6);
    const to = at("c", 0.1);
    moveTo(to.x, to.y);
    moveTo(to.x, to.y, 0);
    release(to.x, to.y);
    expect(onDrop).toHaveBeenCalledOnce();
    expect(onDrop.mock.calls[0][0].toMeta).toEqual(onDrop.mock.calls[0][0].groups[1].meta);
    expect(onDrop.mock.calls[0][0].groups[1].ids).toContain("a");
  });

  it("draws every live card as a focusable draggable, and a record as one that is not", () => {
    draw(
      <SortableBoard<Meta>
        groups={groupsOf({ z: [card("a"), card("r", { asOf: "2026-01-01" } as Partial<Card>)] })}
        onDrop={() => {}}
        isRecord={(c) => !!c.asOf}
        renderCard={(c) => <div className="card">{c.title}</div>}
        renderGroup={(g, body, { dropRef }) => (
          <section key={g.key} data-drag-group-box={g.key} ref={dropRef as never}>
            {body}
          </section>
        )}
      />,
    );
    const a = document.querySelector('[data-drag-row="a"]')!;
    expect(a.getAttribute("role")).toBe("button");
    expect(a.getAttribute("tabindex")).toBe("0");
    expect(a.getAttribute("aria-roledescription")).toBe("draggable card");
    const r = document.querySelector('[data-drag-row="r"]')!;
    expect(r.getAttribute("aria-disabled")).toBe("true");
  });
});

// The Team board's dots (zonefold.ts) say where the plan is cut. While a card
// is in hand they stand where they will once it is dropped there.
describe("the cut while a card is in hand", () => {
  const Cut = ({ groups, onDrop = vi.fn() }: { groups: BoardGroup<Meta>[]; onDrop?: () => void }) => (
    <SortableBoard<Meta>
      groups={groups}
      onDrop={onDrop}
      cutOf={(g, after) => {
        const cards = after.cardsOf(g.key);
        const cut = cutAfter([cards], 4, after.nested);
        return cut && { before: cards[cut.at]?.itemId ?? null, folded: false, node: <i data-drag-spacer="" className="dots" /> };
      }}
      renderCard={(c) => <div className="card">{c.title}</div>}
      renderGroup={(g, body, { dropRef }) => (
        <section key={g.key} ref={dropRef as never}>
          {body}
        </section>
      )}
    />
  );
  // What is drawn in a group, top to bottom: "*" the landing card, "|" the dots.
  const seen = (key: string) =>
    [...document.querySelectorAll<HTMLElement>(`[data-drag-group-box="${key}"] :is([data-drag-row], [data-drag-ghost], .dots)`)]
      .filter((e) => !e.classList.contains("drag-row-lifted"))
      .map((e) => (e.className === "dots" ? "|" : e.dataset.dragRow ?? "*"))
      .join("");
  const cards = (ids: string) => [...ids].map((id) => card(id));
  const over = (id: string, down: number) => {
    const p = at(id, down);
    moveTo(p.x, p.y);
  };

  it("moves up a card when one from below it is held above it", () => {
    draw(<Cut groups={groupsOf({ z: cards("abcdef") })} />);
    expect(seen("z")).toBe("abcd|ef");
    const p = press("f");
    moveTo(p.x, p.y - 10);
    expect(seen("z")).toBe("abcd|e*");
    over("b", 0.1);
    expect(seen("z")).toBe("a*bc|de");
  });

  it("moves down a card when one from above it is held below it", () => {
    draw(<Cut groups={groupsOf({ z: cards("abcdef") })} />);
    press("a");
    over("f", 0.9);
    expect(seen("z")).toBe("bcde|f*");
  });

  it("stands under the landing card that is the fourth, and above the one that is the fifth", () => {
    draw(<Cut groups={groupsOf({ z: cards("abcdef") })} />);
    press("f");
    over("d", 0.1);
    expect(seen("z")).toBe("abc*|de");
    over("d", 0.9);
    expect(seen("z")).toBe("abcd|*e");
  });

  it("appears in the group a fifth card is held over, and goes from the one it leaves with four", () => {
    draw(<Cut groups={groupsOf({ y: cards("abcde"), z: cards("pqrs") })} />);
    press("a");
    over("q", 0.1);
    expect(seen("y")).toBe("bcde");
    expect(seen("z")).toBe("p*qr|s");
  });

  it("does not count a card held as a subtask, and counts a subtask pulled out", () => {
    const sub = card("s", { parent: "a" });
    draw(<Cut groups={groupsOf({ z: [card("a"), sub, ...cards("bcde")] })} />);
    expect(seen("z")).toBe("asbcd|e");
    press("s");
    over("e", 0.9);
    expect(seen("z")).toBe("abcd|e*");
    over("c", 0.1);
    expect(seen("z")).toBe("ab*c|de");
  });

  it("comes back to where it was when the card is let go by Escape", () => {
    draw(<Cut groups={groupsOf({ z: cards("abcdef") })} />);
    press("f");
    over("b", 0.1);
    act(() => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    });
    expect(seen("z")).toBe("abcd|ef");
  });
});

describe("the landing card of a parent", () => {
  const drawWith = (groups: BoardGroup<Meta>[], parents: Set<string>) =>
    draw(
      <SortableBoard<Meta>
        groups={groups}
        onDrop={() => {}}
        hasSubtasks={(c) => parents.has(c.itemId)}
        renderCard={(c) => <div className="card">{c.title}</div>}
        renderGroup={(g, body, { dropRef }) => (
          <section key={g.key} ref={dropRef as never}>
            {body}
          </section>
        )}
      />,
    );

  it("shows the folded chevron a card with subtasks shows, and none on a plain card's", () => {
    drawWith(groupsOf({ z: [card("p"), card("a"), card("b")] }), new Set(["p"]));
    press("p");
    moveTo(20, 30);
    let b = at("b", 0.9);
    moveTo(b.x, b.y);
    const ghost = document.querySelector("[data-drag-ghost]")!;
    expect(ghost.querySelector(".card-subs-toggle")).not.toBeNull();
    expect(ghost.querySelector(".card-subs-toggle")!.tagName).not.toBe("BUTTON");
    release(b.x, b.y);
    press("a");
    moveTo(20, 30);
    b = at("b", 0.9);
    moveTo(b.x, b.y);
    expect(document.querySelector("[data-drag-ghost] .card-subs-toggle")).toBeNull();
    release(b.x, b.y);
  });
});

// The Me board's own writes for a drop — what reaches the server.
describe("a drop on the Me board", () => {
  const today = todayIso();
  const mine = (itemId: string, over: Partial<Card> = {}): Card =>
    card(itemId, { zone: "yellow", team: "alpha", startDate: today, day: today, sprintStart: today, ...over });
  const board = (cards: Card[]): Board =>
    ({
      title: "test",
      url: "",
      cards,
      teams: ["alpha"],
      members: [{ login: "bob" }],
      domains: [],
      sprintStates: { alpha: { current: today } },
    }) as unknown as Board;
  const store = new Map<string, string>();
  beforeEach(() => {
    store.clear();
    vi.spyOn(window.localStorage, "getItem").mockImplementation((k) => store.get(k) ?? null);
  });
  const drawMe = (cards: Card[], provider: Partial<Provider>, extra: Record<string, unknown> = {}) => {
    const props = {
      // Whatever else the board asks of its provider answers with nothing.
      provider: new Proxy(provider, {
        get: (t, k) => (t as Record<string | symbol, unknown>)[k] ?? (() => Promise.resolve([])),
      }) as Provider,
      me: "bob",
      selectedDate: today,
      avatars: {},
      names: {},
      teamFilter: null,
      onSetFilter: vi.fn(),
      patchCard: vi.fn(),
      addCard: vi.fn(),
      replaceCard: vi.fn(),
      removeCard: vi.fn(),
      reorderCards: vi.fn(),
      reload: vi.fn(),
      onError: vi.fn(),
      onOpen: vi.fn(),
      board: board(cards),
      viewAs: null,
      onViewAs: vi.fn(),
      connectHint: "",
      teams: ["alpha"],
      ...extra,
    };
    draw(<MeBoard {...(props as unknown as Parameters<typeof MeBoard>[0])} />);
    return props;
  };
  const settle = () => act(async () => {
    await new Promise((r) => setTimeout(r, 0));
  });

  it("puts a card dropped on a folded parent last under it in ONE request — the re-parent and the place together", async () => {
    const provider = {
      moveTo: vi.fn().mockResolvedValue({ moved: 1 }),
      patchCard: vi.fn().mockResolvedValue(mine("x")),
      moveCard: vi.fn().mockResolvedValue(undefined),
      moveCardBefore: vi.fn().mockResolvedValue(undefined),
    };
    const props = drawMe([mine("p"), mine("p1", { parent: "p" }), mine("x")], provider);
    press("x");
    moveTo(20, 30);
    const p = at("p", 0.5, 0.8);
    moveTo(p.x, p.y);
    release(p.x, p.y);
    await settle();
    expect(provider.moveTo).toHaveBeenCalledOnce();
    expect(provider.moveTo).toHaveBeenCalledWith("x", { after: "p1", parent: "p" });
    expect(provider.patchCard).not.toHaveBeenCalled();
    expect(provider.moveCard).not.toHaveBeenCalled();
    expect(props.reload).toHaveBeenCalled();
  });

  const planned = (...ids: string[]) => ids.map((id) => mine(id, { zone: "gray" }));
  const drawn = () => [...document.querySelectorAll<HTMLElement>("[data-drag-row]")].map((e) => e.dataset.dragRow);

  it("folds the planned band below its fourth task behind an arrow, and unfolds it", () => {
    drawMe([...planned("a", "b", "c", "d", "e", "f"), ...["u1", "u2", "u3", "u4", "u5"].map((id) => mine(id))], {});
    expect(drawn().filter((id) => id!.length === 1)).toEqual(["a", "b", "c", "d"]);
    // Only the planned band folds.
    expect(drawn()).toContain("u5");
    const arrow = document.querySelector<HTMLButtonElement>(".zone-fold")!;
    expect(arrow.title).toBe("Show 2 more");
    act(() => arrow.click());
    expect(drawn().filter((id) => id!.length === 1)).toEqual(["a", "b", "c", "d", "e", "f"]);
    expect(document.querySelector(".zone-fold")!.getAttribute("aria-expanded")).toBe("true");
  });

  it("counts on into the green band, and folds all of that band's cards when they are all below", () => {
    const green = ["x", "y", "z"].map((id) => mine(id, { zone: "green" }));
    drawMe([...planned("a", "b", "c"), ...green], {});
    expect(drawn()).toEqual(["a", "b", "c", "x"]);
    expect(document.querySelector<HTMLElement>(".zone-fold")!.title).toBe("Show 2 more");
    act(() => root!.unmount());
    root = null;
    drawMe([...planned("a", "b", "c", "d"), ...green], {});
    expect(drawn()).toEqual(["a", "b", "c", "d"]);
    const zones = document.querySelectorAll(".zone-area").length;
    act(() => document.querySelector<HTMLButtonElement>(".zone-fold")!.click());
    expect(drawn()).toEqual(["a", "b", "c", "d", "x", "y", "z"]);
    expect(document.querySelectorAll(".zone-area").length).toBe(zones);
    // Unfolded, the arrow stands below everything it unfolded.
    const arrows = document.querySelectorAll(".zone-fold");
    expect(arrows.length).toBe(1);
    expect([...document.querySelectorAll("[data-drag-row], .zone-fold")].at(-1)).toBe(arrows[0]);
  });

  // The first card folded away shows through under the arrow, fading out: a
  // hint that there is more, not a card to act on or to drop next to.
  it("shows the next card under the arrow as a picture, from the green band too, and none once unfolded", () => {
    drawMe(planned("a", "b", "c", "d", "e", "f"), {});
    const peek = () => document.querySelector<HTMLElement>(".zone-peek");
    expect(peek()!.textContent).toContain("e");
    expect(peek()!.hasAttribute("inert")).toBe(true);
    expect(peek()!.querySelector("[data-drag-row]")).toBeNull();
    act(() => document.querySelector<HTMLButtonElement>(".zone-fold")!.click());
    expect(peek()).toBeNull();
    act(() => root!.unmount());
    root = null;
    drawMe([...planned("a", "b", "c", "d"), mine("x", { zone: "green" })], {});
    expect(peek()!.textContent).toContain("x");
    // In its own band: a green card never reads as a planned one.
    expect(peek()!.closest(".zone-area")!.querySelector(".zone-spine")!.textContent).toBe(ZONES.green.spine);
  });

  it("draws no arrow for four planned tasks", () => {
    drawMe(planned("a", "b", "c", "d"), {});
    expect(document.querySelector(".zone-fold")).toBeNull();
  });

  it("lands a card dropped at the end of the folded band above the arrow, not behind what is folded", async () => {
    const provider = { moveCard: vi.fn().mockResolvedValue(undefined), moveCardBefore: vi.fn().mockResolvedValue(undefined) };
    drawMe(planned("a", "b", "c", "d", "e", "f"), provider);
    const p = press("a");
    moveTo(p.x, p.y + 10);
    const d = at("d", 0.5);
    moveTo(d.x, d.y + 200);
    const ghost = document.querySelector("[data-drag-ghost]")!;
    expect(ghost.compareDocumentPosition(document.querySelector(".zone-fold")!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    release(d.x, d.y + 200);
    await settle();
    expect(provider.moveCard).toHaveBeenCalledWith("a", "d");
  });

  it("says so and reloads the board when that request fails", async () => {
    const provider = { moveTo: vi.fn().mockRejectedValue(new Error("nope")), patchCard: vi.fn(), moveCard: vi.fn() };
    const props = drawMe([mine("p"), mine("p1", { parent: "p" }), mine("x")], provider);
    press("x");
    moveTo(20, 30);
    const p = at("p", 0.5, 0.8);
    moveTo(p.x, p.y);
    release(p.x, p.y);
    await settle();
    expect(props.onError).toHaveBeenCalledWith("nope");
    expect(props.reload).toHaveBeenCalled();
  });

  it("unfolds again a plan group whose head was lifted and let go by Escape", () => {
    const epic = { uid: "e", type: "epic", title: "Epic" };
    drawMe([mine("a", { parent: "e", lineage: [epic] } as Partial<Card>), mine("b", { parent: "e", lineage: [epic] } as Partial<Card>)], {}, { groupByParent: true });
    const head = document.querySelector("[data-drag-row^='plan:']")!.getAttribute("data-drag-row")!;
    act(() => {
      (document.querySelector(`[data-drag-row="${head}"] .group-head-toggle`) as HTMLElement).click();
    });
    expect(document.querySelector('[data-drag-row="a"]')).not.toBeNull();
    press(head);
    moveTo(20, 60);
    expect(document.querySelector('[data-drag-row="a"]')).toBeNull(); // folded for the flight
    act(() => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
    });
    expect(document.querySelector('[data-drag-row="a"]')).not.toBeNull();
  });
});
