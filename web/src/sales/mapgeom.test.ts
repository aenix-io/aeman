import { describe, expect, it } from "vitest";

import { countTicks, stack } from "./chartgeom";
import { CENTER, DOT_R, MAX_DOTS, RING_R, dotPositions, initials, logoUrl, ringSplit } from "./mapgeom";

describe("ringSplit", () => {
  it("keeps up to twelve on the inner ring", () => {
    expect(ringSplit(0)).toEqual([0, 0]);
    expect(ringSplit(12)).toEqual([12, 0]);
  });

  it("opens a second ring past twelve and shares by circumference", () => {
    const [a, b] = ringSplit(14);
    expect(a + b).toBe(14);
    expect(b).toBeGreaterThan(a);
  });

  it("draws no more than both rings hold", () => {
    const [a, b] = ringSplit(100);
    expect(a + b).toBe(MAX_DOTS);
  });
});

describe("dotPositions", () => {
  it("starts at the top and spaces dots evenly on the ring", () => {
    const p = dotPositions(4);
    expect(p[0]).toMatchObject({ x: CENTER, y: CENTER - RING_R[0], ring: 0 });
    expect(p[1].x).toBeCloseTo(CENTER + RING_R[0]);
  });

  it("never lets two dots touch, however full the card", () => {
    for (const n of [5, 12, 13, 20, 32, 40]) {
      const p = dotPositions(n);
      for (let i = 0; i < p.length; i++) {
        for (let j = i + 1; j < p.length; j++) {
          expect(Math.hypot(p[i].x - p[j].x, p[i].y - p[j].y)).toBeGreaterThan(DOT_R * 2 + 6);
        }
      }
    }
  });
});

describe("initials and logos", () => {
  it("takes two letters", () => {
    expect(initials("Acme Cloud")).toBe("AC");
    expect(initials("Hetzner")).toBe("HE");
    expect(initials("")).toBe("?");
  });

  it("asks the favicon service for the bare host", () => {
    expect(logoUrl("https://www.acme.io/about")).toBe("https://icons.duckduckgo.com/ip3/www.acme.io.ico");
    expect(logoUrl(undefined)).toBeUndefined();
  });
});

describe("count axes", () => {
  it("steps by whole numbers", () => {
    expect(countTicks(2, 4)).toEqual([0, 1, 2]);
    expect(countTicks(0, 4)).toEqual([0, 1]);
    expect(countTicks(37, 4).every((t) => Number.isInteger(t))).toBe(true);
    expect(countTicks(37, 4).at(-1)).toBeGreaterThanOrEqual(37);
  });

  it("stacks segments bottom up", () => {
    expect(stack([2, 0, 3])).toEqual([
      { y0: 0, y1: 2 },
      { y0: 2, y1: 2 },
      { y0: 2, y1: 5 },
    ]);
  });
});
