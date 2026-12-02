import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

import type { Review } from "../access";
import { AccessContext } from "../accessContext";
import type { Board, Card, Provider } from "../providers/types";
import { StrategyBoard } from "./StrategyBoard";

// The Strategy board under an access policy (docs/design/access.md): a row
// the visitor may not edit offers no add, no ×, no status menu and a
// disabled owner menu that says why; a root plan item is offered only where
// the no-team group's Strategy is theirs to edit.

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

const card = (over: Partial<Card>): Card =>
  ({ itemId: "c", title: "a card", assignees: [], progress: 0, ...over }) as Card;

const ini = card({ itemId: "i", title: "Billing", type: "initiative", team: "core" });
const epic = card({ itemId: "e", title: "Invoices", type: "epic", parent: "i", lineage: [{ uid: "i", type: "initiative", title: "Billing" }] });
const task = card({
  itemId: "t", title: "Render PDF", parent: "e", team: "core", startDate: "2026-12-01",
  lineage: [{ uid: "i", type: "initiative", title: "Billing" }, { uid: "e", type: "epic", title: "Invoices" }],
});

const board = (cards: Card[]): Board =>
  ({ title: "t", url: "", cards, teams: ["core"], members: [], domains: [], sprintStates: {} }) as unknown as Board;

function draw(review: Review | null) {
  return renderToStaticMarkup(
    <AccessContext.Provider value={review}>
      <StrategyBoard
        board={board([ini, epic, task])}
        filters={{ teams: [], customers: [], owners: [], statuses: [] }}
        onFilters={vi.fn()}
        provider={{} as Provider}
        roster={["core"]}
        patchCard={vi.fn()}
        addCard={vi.fn()}
        replaceCard={vi.fn()}
        removeCard={vi.fn()}
        reload={vi.fn()}
        onError={vi.fn()}
        onOpen={vi.fn()}
        focusId={null}
        me="kvaps"
      />
    </AccessContext.Provider>,
  );
}

const viewOnly: Review = {
  enabled: true,
  admin: false,
  teams: [
    { team: "core", verbs: { team: ["view"], backlog: ["view"], strategy: ["view"] } },
    { team: "", verbs: { team: ["view"], backlog: ["view"], strategy: ["view"] } },
  ],
};
const planner: Review = {
  enabled: true,
  admin: false,
  teams: [
    { team: "core", verbs: { team: ["view"], backlog: ["view"], strategy: ["view", "edit"] } },
    { team: "", verbs: { team: ["view"], backlog: ["view"], strategy: ["view", "edit"] } },
  ],
};

describe("the Strategy board under an access policy", () => {
  it("offers a viewer no add, no ×, no status menu, and says why the owner menu is shut", () => {
    const html = draw(viewOnly);
    expect(html).not.toContain("strategy-row-add");
    expect(html).not.toContain("strategy-status-button");
    expect(html).not.toContain("strategy-row-addroot");
    expect(html).toContain("Your role on this team does not let you change this");
  });

  it("offers a strategy editor every control on the plan", () => {
    const html = draw(planner);
    expect(html).toContain("strategy-row-add");
    expect(html).toContain("strategy-status-button");
    expect(html).toContain("strategy-row-addroot");
    expect(html).not.toContain("Your role on this team does not let you change this");
  });

  it("draws every control with no policy", () => {
    const html = draw(null);
    expect(html).toContain("strategy-row-add");
    expect(html).toContain("strategy-row-addroot");
  });
});
