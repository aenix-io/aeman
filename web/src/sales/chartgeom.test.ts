import { describe, expect, it } from "vitest";

import { bandLayout, columnPath, hbarPath, labelEvery, ticks } from "./chartgeom";

// The chart marks: bars grow from one baseline, square there and rounded
// (4px) at the data end; a bar never exceeds 24px across, the rest of the band
// is air; touching bars in a group are 2px apart.
describe("columnPath", () => {
  it("rounds the top corners and keeps the baseline square", () => {
    expect(columnPath(10, 20, 16, 80)).toBe("M10,100V24Q10,20 14,20H22Q26,20 26,24V100Z");
  });

  it("shrinks the rounding for a bar shorter than the radius", () => {
    expect(columnPath(0, 98, 10, 2)).toBe("M0,100V100Q0,98 2,98H8Q10,98 10,100V100Z");
  });

  it("draws nothing for a zero value", () => {
    expect(columnPath(0, 100, 10, 0)).toBe("");
  });
});

describe("hbarPath", () => {
  it("rounds the right end and keeps the left (baseline) end square", () => {
    expect(hbarPath(100, 10, 50, 16)).toBe("M100,10H146Q150,10 150,14V22Q150,26 146,26H100Z");
  });

  it("draws nothing for a zero value", () => {
    expect(hbarPath(100, 10, 0, 16)).toBe("");
  });
});

describe("bandLayout", () => {
  it("caps each bar at 24px and centres the group in its band", () => {
    const l = bandLayout(600, 6, 1);
    expect(l.band).toBe(100);
    expect(l.bar).toBe(24);
    expect(l.offset(0, 0)).toBe(38);
  });

  it("puts a 2px gap between the bars of one group", () => {
    const l = bandLayout(600, 6, 2);
    expect(l.offset(0, 1) - l.offset(0, 0)).toBe(l.bar + 2);
  });

  it("narrows the bars to fit a crowded band, leaving air", () => {
    const l = bandLayout(120, 12, 2);
    expect(l.band).toBe(10);
    expect(l.bar * 2 + 2).toBeLessThan(l.band);
    expect(l.bar).toBeGreaterThan(0);
  });
});

describe("ticks", () => {
  it("splits a nice axis top into even steps from zero", () => {
    expect(ticks(240_000, 4)).toEqual([0, 62_500, 125_000, 187_500, 250_000]);
    expect(ticks(7, 2)).toEqual([0, 5, 10]);
  });

  it("gives a flat axis a top of one rather than a zero-height chart", () => {
    expect(ticks(0, 2)).toEqual([0, 0.5, 1]);
  });
});

describe("labelEvery", () => {
  it("labels every category when the band is wide enough, else every second or third", () => {
    expect(labelEvery(60, 44)).toBe(1);
    expect(labelEvery(30, 44)).toBe(2);
    expect(labelEvery(15, 44)).toBe(3);
  });
});
