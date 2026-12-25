import { describe, expect, it, vi } from "vitest";
import type { WatchFrame } from "./api/resources";
import { frameGate } from "./framegate";

const frame = (kind: "Card" | "Ordering" | "Queue", seq?: number) =>
  ({ type: "MODIFIED", kind, object: {}, ...(seq === undefined ? {} : { seq }) }) as unknown as WatchFrame;

// A tab with writes the test begins and answers by hand.
const tab = () => {
  let own = 0;
  let inFlight = 0;
  let waiters: (() => void)[] = [];
  const applied: (number | undefined)[] = [];
  const relist = vi.fn();
  const gate = frameGate({
    apply: (f) => applied.push((f as { seq?: number }).seq),
    relist,
    busy: () => inFlight > 0,
    idle: () => (inFlight === 0 ? Promise.resolve() : new Promise<void>((r) => waiters.push(r))),
    written: () => own,
  });
  return {
    gate,
    applied,
    relist,
    begin: () => {
      inFlight++;
    },
    answer: (seq: number) => {
      own = Math.max(own, seq);
      inFlight--;
      if (inFlight === 0) {
        waiters.forEach((w) => w());
        waiters = [];
      }
    },
  };
};
const turn = () => new Promise((r) => setTimeout(r, 5));

describe("a frame of the watch beside this tab's own writes", () => {
  it("is applied when it was built after the last of them, or this tab made none", () => {
    const t = tab();
    t.gate.take(frame("Ordering", 5));
    t.begin();
    t.answer(10);
    t.gate.take(frame("Card", 10));
    t.gate.take(frame("Ordering", 11));
    expect(t.applied).toEqual([5, 10, 11]);
    expect(t.relist).not.toHaveBeenCalled();
  });

  // Reported 2026-12-25: a card dragged into another band went back.
  it("is not applied when it was built before the write and came after its answer: the board is listed again", () => {
    const t = tab();
    t.begin();
    t.answer(10);
    t.gate.take(frame("Ordering", 9));
    t.gate.take(frame("Card", 8));
    expect(t.applied).toEqual([]);
    // Once: that listing holds what both of them say.
    expect(t.relist).toHaveBeenCalledOnce();
  });

  it("lists again for a later write's stale frames too", () => {
    const t = tab();
    t.begin();
    t.answer(10);
    t.gate.take(frame("Ordering", 9));
    t.begin();
    t.answer(20);
    t.gate.take(frame("Ordering", 15));
    expect(t.relist).toHaveBeenCalledTimes(2);
  });

  it("waits while a write is on its way, then is judged by that write, in the order it came", async () => {
    const t = tab();
    t.begin();
    t.gate.take(frame("Card", 9));
    t.gate.take(frame("Ordering", 10));
    t.gate.take(frame("Card", 11));
    expect(t.applied).toEqual([]);
    t.answer(10);
    await turn();
    expect(t.applied).toEqual([10, 11]);
    expect(t.relist).toHaveBeenCalledOnce();
  });

  // Into another band is two writes, the zone and then the place: a frame
  // between them holds the zone and not the place.
  it("is not let through between the two writes of one gesture", async () => {
    const t = tab();
    t.begin();
    t.gate.take(frame("Ordering", 12));
    t.answer(10);
    t.begin();
    await turn();
    expect(t.applied).toEqual([]);
    t.answer(20);
    await turn();
    expect(t.applied).toEqual([]);
    expect(t.relist).toHaveBeenCalledOnce();
  });

  it("goes straight through when it is of a kind no drag changes, and when the server numbers nothing", () => {
    const t = tab();
    t.begin();
    t.gate.take(frame("Queue", 1));
    expect(t.applied).toEqual([1]);
    t.answer(10);
    t.gate.take(frame("Ordering"));
    expect(t.applied).toEqual([1, undefined]);
  });

  it("is dropped with the watch it came from", async () => {
    const t = tab();
    t.begin();
    t.gate.take(frame("Card", 30));
    t.gate.close();
    t.answer(10);
    await turn();
    expect(t.applied).toEqual([]);
  });
});
