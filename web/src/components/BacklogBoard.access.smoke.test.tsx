import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

import type { Review } from "../access";
import { AccessContext } from "../accessContext";
import type { Board, Card, Provider } from "../providers/types";
import { BacklogBoard } from "./BacklogBoard";

// The Backlog board under an access policy (docs/design/access.md): the
// server's review decides, the board only stops offering what it would
// refuse — the add gaps, the ×, Take and the owner menu.

const card = (over: Partial<Card>): Card =>
  ({ itemId: "c", title: "a task", assignees: [], progress: 0, parked: true, ...over }) as Card;

const board = (cards: Card[]): Board =>
  ({ title: "t", url: "", cards, teams: ["portal", "ops"], members: [], domains: [], sprintStates: {} }) as unknown as Board;

const viewer: Review = {
  enabled: true,
  admin: false,
  teams: [
    { team: "portal", verbs: { team: ["view"], backlog: ["view"], strategy: ["view"] } },
    { team: "ops", verbs: { team: ["view", "edit"], backlog: ["view", "edit"], strategy: ["view"] } },
  ],
};

function draw(cards: Card[], review: Review | null, teams = ["portal", "ops"]) {
  return renderToStaticMarkup(
    <AccessContext.Provider value={review}>
      <BacklogBoard
        board={board(cards)}
        provider={{} as Provider}
        roster={["portal", "ops"]}
        teamFilter={teams}
        onSetFilter={vi.fn()}
        avatars={{}}
        names={{}}
        patchCard={vi.fn()}
        addCard={vi.fn()}
        removeCard={vi.fn()}
        reorderCards={vi.fn()}
        reload={vi.fn()}
        onOpen={vi.fn()}
        onError={vi.fn()}
        me="kvaps"
      />
    </AccessContext.Provider>,
  );
}

const rowOf = (html: string, title: string) => {
  const at = html.indexOf(title);
  return html.slice(html.lastIndexOf('class="card backlog-card', at), html.indexOf("data-insert-gap", at));
};

describe("the Backlog board under an access policy", () => {
  const mine = card({ itemId: "o1", title: "Ops work", team: "ops" });
  const theirs = card({ itemId: "p1", title: "Portal work", team: "portal" });

  it("offers the ×, Take and the owner menu only on cards the visitor may edit", () => {
    const html = draw([mine, theirs], viewer);
    const own = rowOf(html, "Ops work");
    const other = rowOf(html, "Portal work");
    expect(own).toContain("backlog-row-remove");
    expect(own).toContain("backlog-take-btn");
    expect(other).not.toContain("backlog-row-remove");
    expect(other).not.toContain("backlog-take-btn");
    expect(other).toMatch(/<button[^>]*disabled=""[^>]*title="Your role on this team does not let you change this"|title="Your role on this team does not let you change this"[^>]*disabled=""/);
  });

  it("draws no add gap where no backlog on screen is the visitor's to edit", () => {
    expect(draw([theirs], viewer, ["portal"])).not.toContain("data-insert-gap");
    expect(draw([theirs], viewer, ["portal", "ops"])).toContain("data-insert-gap");
  });

  it("draws everything when no policy is on, or before the review arrives", () => {
    for (const review of [null, { enabled: false, admin: false, teams: [] }]) {
      const html = draw([theirs], review, ["portal"]);
      expect(html).toContain("backlog-row-remove");
      expect(html).toContain("data-insert-gap");
    }
  });
});
