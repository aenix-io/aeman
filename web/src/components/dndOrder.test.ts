import { describe, expect, it } from "vitest";
import { placeIn } from "./dndOrder";

// Where a dropped card is anchored: on a neighbour from its OWN group (a
// zone band, a Team cell) — the row above it, else the row below it — and
// only for a card alone in its group on the board's order. The anchor and a
// parent change travel as ONE move request (S22).
describe("placeIn", () => {
  const order = ["q", "a", "b", "c", "z"];

  it("is after the row above the card in its group", () => {
    expect(placeIn(["a", "b", "c"], "b", order)).toEqual({ after: "a" });
  });

  it("is before the row below a card that landed first in its group", () => {
    expect(placeIn(["b", "a", "c"], "b", order)).toEqual({ before: "a" });
  });

  it("is after the card before it in the board's order when it is alone in its group", () => {
    expect(placeIn(["z"], "z", order)).toEqual({ after: "c" });
    expect(placeIn(["q"], "q", order)).toEqual({ after: null });
  });
});
