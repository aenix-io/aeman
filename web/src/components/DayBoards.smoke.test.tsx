import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { describe, expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { MeBoard } from "./MeBoard";
import { TeamBoard } from "./TeamBoard";
import type { Board, Card, Provider } from "../providers/types";
import { todayIso } from "../date";

// The day boards' insert "+": no add box at the foot of a band any more —
// every gap of a cell (Team: a person's column × a band; Me: the band) has an
// insert "+" that types a card in right there (insertgap.ts), and an empty
// cell has one shown on hover. The Me board adds in ONE band, the unplanned
// one, so only that band has gaps there. Markup only.

const store = new Map<string, string>();
globalThis.localStorage = {
  getItem: (k: string) => store.get(k) ?? null,
  setItem: (k: string, v: string) => void store.set(k, v),
  removeItem: (k: string) => void store.delete(k),
  clear: () => store.clear(),
  key: () => null,
  get length() {
    return store.size;
  },
} as Storage;
globalThis.window ??= { matchMedia: () => ({ matches: false, addEventListener: () => {}, removeEventListener: () => {} }) } as never;

const today = todayIso();
const card = (over: Partial<Card>): Card =>
  ({ itemId: "c", title: "a card", assignees: ["bob"], progress: 0, team: "alpha", startDate: today, day: today, sprintStart: today, ...over }) as Card;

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

const common = {
  provider: {} as Provider,
  me: "bob",
  selectedDate: today,
  avatars: {},
  names: {},
  teamFilter: null,
  onSetFilter: vi.fn(),
  onAddTeam: vi.fn(),
  onRemoveTeam: vi.fn(),
  onRenameTeam: vi.fn(),
  patchCard: vi.fn(),
  addCard: vi.fn(),
  replaceCard: vi.fn(),
  removeCard: vi.fn(),
  reorderCards: vi.fn(),
  reload: vi.fn(),
  onError: vi.fn(),
  onOpen: vi.fn(),
};

describe("the Team grid's insert +", () => {
  const draw = (cards: Card[]) =>
    renderToStaticMarkup(
      <TeamBoard
        {...common}
        board={board(cards)}
        onSelectDate={vi.fn()}
        liveSprints={{ alpha: { current: today } } as never}
        roster={["alpha"]}
        track={(p) => p}
      />,
    );

  it("has no add box at the foot of a band, and a + in every gap of a cell", () => {
    const html = draw([card({ itemId: "a", zone: "gray" }), card({ itemId: "b", zone: "gray" })]);
    expect(html).not.toContain(">+ add<");
    // bob's planned cell: above the first card, between the two, below the last.
    const planned = html.slice(html.indexOf(">PLANNED<"), html.indexOf(">NICE TO HAVE<"));
    expect(planned.match(/data-insert-gap="/g)?.length).toBe(3);
    expect(planned.indexOf('data-insert-gap="1"')).toBeGreaterThan(planned.indexOf("drag-row"));
  });

  it("gives an empty cell one +, shown on hover of the cell", () => {
    const html = draw([card({ itemId: "a", zone: "gray" })]);
    expect(html).toContain("insert-gap insert-gap-empty");
  });
});

describe("the Me board's insert +", () => {
  const draw = (cards: Card[]) =>
    renderToStaticMarkup(
      <MeBoard
        {...common}
        board={board(cards)}
        viewAs={null}
        onViewAs={vi.fn()}
        connectHint=""
        teams={["alpha"]}
      />,
    );

  it("has no add box, and gaps only in the unplanned band — the one it adds in", () => {
    const html = draw([card({ itemId: "u", zone: "yellow" }), card({ itemId: "p", zone: "gray" }), card({ itemId: "r", zone: "red" })]);
    expect(html).not.toContain(">+ add<");
    const total = html.match(/data-insert-gap="/g)?.length ?? 0;
    expect(total).toBe(2); // above and below the one unplanned card
  });
});

// A band's vertical label is CENTRED in its band, whatever the band's height
// — the Team grid's cells and the Me board's bands alike (both draw
// .zone-spine inside .zone-area). Stretched to the band's height, the label
// leaned on text-align to centre itself, and in a tall band it drifted to
// the top; centred as an item, it cannot.
describe("a band's label", () => {
  const css = readFileSync(fileURLToPath(new URL("../styles.css", import.meta.url)), "utf8");
  const spine = css.match(/\.zone-spine \{[^}]*\}/)?.[0] ?? "";

  it("is centred in its band, never stretched, sticky or pinned to the top", () => {
    expect(spine).toMatch(/align-self: center;/);
    expect(spine).not.toMatch(/position:\s*sticky/);
    expect(spine).not.toMatch(/align-self:\s*(flex-start|start|stretch)/);
  });

  it("is drawn by both day boards inside their bands", () => {
    const team = renderToStaticMarkup(
      <TeamBoard
        {...common}
        board={board([])}
        onSelectDate={vi.fn()}
        liveSprints={{ alpha: { current: today } } as never}
        roster={["alpha"]}
        track={(p) => p}
      />,
    );
    const me = renderToStaticMarkup(
      <MeBoard {...common} board={board([])} viewAs={null} onViewAs={vi.fn()} connectHint="" teams={["alpha"]} />,
    );
    for (const html of [team, me]) {
      expect(html).toMatch(/class="zone-area"[^>]*><span class="zone-spine">/);
    }
  });
});

// The insert "+" ADDS NO HEIGHT: the cards of a band stand exactly as far
// apart as they did before it (origin/main: .zone-cards gap 4px, padding-top
// 4px). A gap is a zero-height line whose negative margin cancels the flex
// gap it adds, and its hover zone and its "+" are laid over the existing
// gap — the "+" out in the band's left field, where the spine is.
describe("the insert + and the spacing of a band", () => {
  const css = readFileSync(fileURLToPath(new URL("../styles.css", import.meta.url)), "utf8");
  const rule = (sel: string) => css.match(new RegExp(`(^|\\n)${sel.replace(/[.]/g, "\\.")} \\{[^}]*\\}`))?.[0] ?? "";

  it("keeps the cards of a band 4px apart, as before", () => {
    const cards = rule(".zone-cards");
    expect(cards).toMatch(/gap: 4px;/);
    expect(cards).toMatch(/padding-top: 4px;/);
  });

  // The end of a band mirrors its start: as much space below the last card
  // as above the first, and no trailing room left by the old add box.
  it("leaves as much below the last card as above the first", () => {
    const cards = rule(".zone-cards");
    const top = /padding-top: (\d+)px;/.exec(cards)?.[1];
    const bottom = /padding-bottom: (\d+)px;/.exec(cards)?.[1];
    expect(top).toBe("4");
    expect(bottom).toBe(top);
    expect(cards).not.toMatch(/padding: /);
  });

  it("is a zero-height line that cancels the flex gap it adds", () => {
    const gap = rule(".insert-gap");
    expect(gap).toMatch(/height: 0;/);
    expect(gap).toMatch(/margin-top: calc\(-1 \* var\(--insert-gap-gap, 4px\)\);/);
    expect(gap).toMatch(/position: relative;/);
  });

  // Right next to the card's left edge: centred 10–12px left of it, in the
  // band's left field, never over the card.
  it("puts the + right beside the card's left edge, not over it", () => {
    const btn = rule(".insert-gap-btn");
    expect(btn).toMatch(/position: absolute;/);
    const left = Number(/left: var\(--insert-gap-left, (-?\d+)px\);/.exec(btn)?.[1]);
    const width = Number(/width: (\d+)px;/.exec(btn)?.[1]);
    const centre = left + width / 2;
    expect(centre).toBeGreaterThanOrEqual(-12);
    expect(centre).toBeLessThanOrEqual(-10);
    expect(left + width).toBeLessThanOrEqual(0);
  });
});

// #290: the Me board draws who else has a card selected — a lead selecting
// it on the Team board — the way the Team board does.
describe("the Me board's presence marks", () => {
  it("draws the lead's selection on the person's card", () => {
    const html = renderToStaticMarkup(
      <MeBoard
        {...common}
        board={board([card({ itemId: "u", zone: "yellow" })])}
        viewAs={null}
        onViewAs={vi.fn()}
        connectHint=""
        teams={["alpha"]}
        presence={{ t1: { login: "lead", card: "u" } }}
      />,
    );
    expect(html).toContain("card-peer-selected");
    expect(html).toContain('title="Selected by lead"');
  });
});

// O11 — the Team board's toolbar wears the boards' one filter dropdown: a
// Team filter (No team among the teams, Manage teams at its foot) and a
// Customer filter, in place of the chip row. The customer choice narrows
// the grid by effective customers, as the server narrows the listing.
describe("the Team board's filters", () => {
  const draw = (cards: Card[], extra: Record<string, unknown> = {}) =>
    renderToStaticMarkup(
      <TeamBoard
        {...common}
        board={{ ...board(cards), customers: [{ id: "cu1", name: "Hidora" }] } as Board}
        onSelectDate={vi.fn()}
        liveSprints={{ alpha: { current: today } } as never}
        roster={["alpha"]}
        track={(p) => p}
        {...extra}
      />,
    );

  it("are the Team and Customer dropdowns, not chips", () => {
    const html = draw([], { teamFilter: [""] });
    expect(html).not.toContain("team-filter-chip");
    expect(html).toMatch(/aria-label="Team filter"[^>]*>Team: No team</);
    expect(html).toMatch(/aria-label="Customer filter"[^>]*>Customer: anyone</);
  });

  it("narrow the grid by effective customers", () => {
    const cards = [
      card({ itemId: "a", title: "For Hidora", zone: "gray", customers: ["cu1"], effectiveCustomers: ["cu1"] }),
      card({ itemId: "b", title: "For nobody", zone: "gray" }),
    ];
    const html = draw(cards, { customerFilter: ["cu1"] });
    expect(html).toContain("For Hidora");
    expect(html).not.toContain("For nobody");
    expect(draw(cards)).toContain("For nobody");
  });
});

// O12 — the Me board's Team filter is the boards' one dropdown, with no
// Manage entry: the Me board manages no roster. It hides the viewer's cards
// of other teams, and a yellow button right of it says how many of the
// day's cards it hides; pressing it clears it. The eye toggle that used to
// decide whether the team chips hid anything is gone. The Me board has no
// Customer filter, and a customer chosen elsewhere hides nothing here.
describe("the Me board's filter", () => {
  const draw = (cards: Card[], extra: Record<string, unknown> = {}) =>
    renderToStaticMarkup(
      <MeBoard
        {...common}
        board={{ ...board(cards), teams: ["alpha", "beta"], customers: [{ id: "cu1", name: "Hidora" }] } as Board}
        viewAs={null}
        onViewAs={vi.fn()}
        connectHint=""
        teams={["alpha", "beta"]}
        {...extra}
      />,
    );
  const cards = [
    card({ itemId: "a", title: "Alpha work", zone: "gray" }),
    card({ itemId: "b", title: "Beta work", zone: "gray", team: "beta" }),
    card({ itemId: "c", title: "More beta work", zone: "gray", team: "beta" }),
  ];

  it("is the Team dropdown alone, with no chips, no eye, no Manage and no Customer", () => {
    const html = draw(cards);
    expect(html).not.toContain("team-filter-chip");
    expect(html).toMatch(/aria-label="Team filter"[^>]*>Team: all</);
    expect(html).not.toContain('aria-label="Customer filter"');
    expect(html).not.toContain("Show only the selected teams");
    expect(html).not.toContain("filter-hidden-btn");
  });

  it("hides what it leaves out, and says how many of the day's cards that is", () => {
    const html = draw(cards, { teamFilter: ["alpha"] });
    expect(html).toContain("Alpha work");
    expect(html).not.toContain("Beta work");
    expect(html).toMatch(/<button[^>]*class="btn filter-hidden-btn"[^>]*>2 more tasks<\/button>/);
  });

  it("ignores a customer chosen on the Team board or the Backlog", () => {
    const html = draw(cards, { customerFilter: ["cu1"] });
    expect(html).toContain("Beta work");
    expect(html).not.toContain("filter-hidden-btn");
  });
});

// The count is of what the board draws: rows and the subtasks nested under
// them. A shown row's subtask of another team is hidden, and counted.
describe("the Me board's N more tasks", () => {
  it("counts a subtask the Team filter hides under a shown row", () => {
    const html = renderToStaticMarkup(
      <MeBoard
        {...common}
        board={{ ...board([
          card({ itemId: "p", title: "Parent", zone: "gray" }),
          card({ itemId: "k", title: "Beta kid", zone: "gray", team: "beta", parent: "p" }),
        ]), teams: ["alpha", "beta"] } as Board}
        teamFilter={["alpha"]}
        viewAs={null}
        onViewAs={vi.fn()}
        connectHint=""
        teams={["alpha", "beta"]}
      />,
    );
    expect(html).toMatch(/>1 more task</);
  });
});

// The day boards' drag (S22): every card is a row the board measures and
// a press lifts — but a RECORD, what a card was on a day its team has moved
// past, does not move. The card in hand is taken out of the list while it
// is dragged. The rows carry no transform of their own and nothing
// follows the pointer: where a card would land is the landing card drawn
// among the rows (dragdrop.ts), as on the Backlog.
describe("the day boards' drag", () => {
  const team = (cards: Card[]) =>
    renderToStaticMarkup(
      <TeamBoard
        {...common}
        board={board(cards)}
        onSelectDate={vi.fn()}
        liveSprints={{ alpha: { current: today } } as never}
        roster={["alpha"]}
        track={(p) => p}
      />,
    );
  const me = (cards: Card[]) =>
    renderToStaticMarkup(
      <MeBoard
        {...common}
        board={board(cards)}
        viewAs={null}
        onViewAs={vi.fn()}
        connectHint=""
        teams={["alpha"]}
      />,
    );

  it("lifts every live card on both boards, each a row of its cell", () => {
    const t = team([card({ itemId: "a", zone: "gray" }), card({ itemId: "b", zone: "red" })]);
    expect(t).toMatch(/data-drag-row="a" data-drag-group="bob::gray"[^>]*class="drag-row drag-row-grab"/);
    expect(t).toMatch(/data-drag-row="b" data-drag-group="bob::red"[^>]*class="drag-row drag-row-grab"/);
    const m = me([card({ itemId: "u", zone: "yellow" })]);
    expect(m).toMatch(/data-drag-row="u" data-drag-group="yellow"[^>]*class="drag-row drag-row-grab"/);
  });

  it("does not lift a record", () => {
    const t = team([card({ itemId: "rec", zone: "gray", asOf: today } as Partial<Card>)]);
    expect(t).toMatch(/data-drag-row="rec" data-drag-group="bob::gray"[^>]*aria-disabled="true" class="drag-row"/);
  });

  it("draws no landing card until a card is lifted, and moves no row", () => {
    const t = team([card({ itemId: "a", zone: "gray" })]);
    expect(t).not.toContain("data-drag-ghost");
    expect(t).not.toMatch(/data-drag-row="a"[^>]*style=/);
  });

  it("has nothing that follows the pointer — as on the Backlog, the landing card is all a drag draws", () => {
    const css = readFileSync(fileURLToPath(new URL("../styles.css", import.meta.url)), "utf8");
    expect(css).not.toMatch(/\.drag-copy|\.dnd-overlay|\.drag-mark/);
    expect(css).toMatch(/\.drag-landing/);
  });

  it("takes the card in hand out of the list while it is dragged, as the Backlog does", () => {
    const css = readFileSync(fileURLToPath(new URL("../styles.css", import.meta.url)), "utf8");
    expect(css).toMatch(/\.drag-row-lifted \{\s*display: none;/);
    expect(css).not.toMatch(/\.drag-row-lifted[^{]*\{[^}]*opacity/);
  });
});
