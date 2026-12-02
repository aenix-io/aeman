import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

import { describe, expect, it } from "vitest";

import { cardResources, mayCard, mayTeam, OPEN_REVIEW, type Review } from "./access";
import type { Card } from "./providers/types";

// The access decision's case table, shared with pkg/board
// (TestAccessCaseTable): the server decides every read and write; the board
// asks the same question only to hide a control the server would refuse, and
// must answer it the same way or it hides what is allowed.
interface Case {
  name: string;
  cards: (Partial<Card> & { itemId: string; title: string; day?: string })[];
  admin?: boolean;
  grants: Record<string, Partial<Record<"team" | "backlog" | "strategy", string[]>>>;
  expect: Record<string, { view: boolean; edit: boolean }>;
}

const cases: Case[] = JSON.parse(
  readFileSync(fileURLToPath(new URL("../../pkg/board/testdata/access_cases.json", import.meta.url)), "utf8"),
);

const reviewOf = (c: Case): Review => ({
  enabled: true,
  admin: c.admin ?? false,
  teams: Object.entries(c.grants).map(([team, g]) => ({
    team,
    verbs: {
      team: (g.team ?? []).flatMap((v) => (v === "edit" ? ["view", "edit"] : [v])),
      backlog: (g.backlog ?? []).flatMap((v) => (v === "edit" ? ["view", "edit"] : [v])),
      strategy: (g.strategy ?? []).flatMap((v) => (v === "edit" ? ["view", "edit"] : [v])),
    },
  })),
});

const asCards = (c: Case): Card[] =>
  c.cards.map((k) => ({ assignees: [], ...k, day: undefined }) as unknown as Card);

describe("the access rules, shared with the server", () => {
  for (const c of cases) {
    it(c.name, () => {
      const cards = asCards(c);
      const review = reviewOf(c);
      for (const [id, want] of Object.entries(c.expect)) {
        const card = cards.find((k) => k.itemId === id)!;
        expect(mayCard(review, card, "view", cards), `${id} view`).toBe(want.view);
        expect(mayCard(review, card, "edit", cards), `${id} edit`).toBe(want.edit);
      }
    });
  }
});

describe("what a card is, for access", () => {
  const cards = [
    { itemId: "E", title: "epic", type: "epic", assignees: [] },
    { itemId: "T", title: "task", parent: "E", parked: true, assignees: [] },
    { itemId: "W", title: "loose", assignees: [] },
  ] as Card[];
  it("is Strategy for a plan item and everything under it, Backlog when parked, Team in work", () => {
    expect(cardResources(cards[0], cards)).toEqual(["strategy"]);
    expect(cardResources(cards[1], cards)).toEqual(["backlog", "strategy"]);
    expect(cardResources(cards[2], cards)).toEqual(["team"]);
  });
  it("falls back to the server's lineage when an ancestor is not on the board", () => {
    const orphan = { itemId: "O", title: "o", parent: "GONE", assignees: [], lineage: [{ uid: "GONE", type: "epic", title: "g" }] } as Card;
    expect(cardResources(orphan, [orphan])).toEqual(["team", "strategy"]);
  });
});

describe("the review's edges", () => {
  it("lets everything with no policy, and before the review has arrived", () => {
    expect(mayTeam(OPEN_REVIEW, "anyone", "team", "edit")).toBe(true);
    expect(mayTeam(null, "anyone", "strategy", "edit")).toBe(true);
  });
  it("lets an admin everything, and a team the review does not name nothing", () => {
    expect(mayTeam({ enabled: true, admin: true, teams: [] }, "ops", "backlog", "edit")).toBe(true);
    expect(mayTeam({ enabled: true, admin: false, teams: [] }, "ops", "backlog", "view")).toBe(false);
  });
});
