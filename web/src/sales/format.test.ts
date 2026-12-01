import { describe, expect, it } from "vitest";

import {
  absoluteDate,
  dayDiff,
  formatMoney,
  formatMoneyExact,
  formatPercent,
  monthLabel,
  niceMax,
  relativeDay,
  signedChange,
} from "./format";

// The day these tests call "today": the server's day (state.today.date), never
// the browser's clock, so the whole module agrees on what "today" is.
const TODAY = "2026-12-01";

describe("dayDiff", () => {
  it("counts calendar days from the first date to the second", () => {
    expect(dayDiff("2026-11-28", TODAY)).toBe(3);
    expect(dayDiff(TODAY, TODAY)).toBe(0);
    expect(dayDiff("2026-12-05", TODAY)).toBe(-4);
  });

  it("crosses a month and a year boundary by calendar, not by 24-hour clock", () => {
    expect(dayDiff("2025-12-31", "2026-01-01")).toBe(1);
    expect(dayDiff("2026-02-28", "2026-03-01")).toBe(1);
  });

  it("reads only the day of a full timestamp", () => {
    expect(dayDiff("2026-11-30T23:59:00Z", TODAY)).toBe(1);
  });
});

describe("relativeDay", () => {
  it("says today and yesterday in words", () => {
    expect(relativeDay(TODAY, TODAY)).toBe("today");
    expect(relativeDay("2026-11-30", TODAY)).toBe("yesterday");
  });

  it("counts older days as 'N d ago'", () => {
    expect(relativeDay("2026-11-28", TODAY)).toBe("3 d ago");
    expect(relativeDay("2026-10-01", TODAY)).toBe("61 d ago");
  });

  it("counts future days forward (an event, an expected close)", () => {
    expect(relativeDay("2026-12-02", TODAY)).toBe("tomorrow");
    expect(relativeDay("2026-12-11", TODAY)).toBe("in 10 d");
  });

  it("draws nothing for a missing date", () => {
    expect(relativeDay(undefined, TODAY)).toBe("");
    expect(relativeDay("", TODAY)).toBe("");
  });
});

describe("absoluteDate", () => {
  it("spells the day out for a title attribute", () => {
    expect(absoluteDate("2026-11-28")).toBe("Sat, 28 Nov 2026");
  });

  it("passes an unreadable value through rather than inventing a date", () => {
    expect(absoluteDate("soon")).toBe("soon");
    expect(absoluteDate(undefined)).toBe("");
  });
});

describe("formatMoney", () => {
  it("keeps small amounts whole", () => {
    expect(formatMoney(0, "EUR")).toBe("€0");
    expect(formatMoney(950, "USD")).toBe("$950");
  });

  it("compacts thousands with a lower-case k, one decimal under ten thousand", () => {
    expect(formatMoney(3400, "USD")).toBe("$3.4k");
    expect(formatMoney(340_000, "USD")).toBe("$340k");
    expect(formatMoney(12_000, "EUR")).toBe("€12k");
  });

  it("drops a trailing .0", () => {
    expect(formatMoney(2000, "USD")).toBe("$2k");
    expect(formatMoney(3_000_000, "EUR")).toBe("€3M");
  });

  it("compacts millions with one decimal", () => {
    expect(formatMoney(1_234_567, "EUR")).toBe("€1.2M");
  });

  it("moves to M rather than printing 1000k", () => {
    expect(formatMoney(999_600, "EUR")).toBe("€1M");
  });

  it("keeps the sign in front of the symbol", () => {
    expect(formatMoney(-45_000, "EUR")).toBe("−€45k");
  });

  it("uses the code itself for a currency without a symbol", () => {
    expect(formatMoney(5000, "CHF")).toBe("CHF 5k");
  });
});

describe("formatMoneyExact", () => {
  it("prints the whole amount with separators for the title attribute", () => {
    expect(formatMoneyExact(1_234_567, "EUR")).toBe("€1,234,567");
  });
});

describe("formatPercent", () => {
  it("reads a ratio as a whole percent and a missing one as a dash", () => {
    expect(formatPercent(0.4166)).toBe("42%");
    expect(formatPercent(null)).toBe("—");
  });
});

describe("signedChange", () => {
  it("is the relative change against the earlier value", () => {
    expect(signedChange(120, 100)).toEqual({ text: "+20%", direction: "up" });
    expect(signedChange(75, 100)).toEqual({ text: "−25%", direction: "down" });
    expect(signedChange(100, 100)).toEqual({ text: "0%", direction: "flat" });
  });

  it("has no percentage when there was nothing before", () => {
    expect(signedChange(50, 0)).toEqual({ text: "new", direction: "up" });
    expect(signedChange(0, 0)).toEqual({ text: "0%", direction: "flat" });
  });
});

describe("monthLabel", () => {
  it("names a YYYY-MM bucket by its short month and year", () => {
    expect(monthLabel("2026-12")).toBe("Dec 2026");
  });

  it("names the forecast's special buckets in words", () => {
    expect(monthLabel("overdue")).toBe("Overdue");
    expect(monthLabel("later")).toBe("Later");
    expect(monthLabel("undated")).toBe("No date");
  });
});

describe("niceMax", () => {
  it("rounds an axis top up to 1, 2, 2.5 or 5 times a power of ten", () => {
    expect(niceMax(0)).toBe(1);
    expect(niceMax(7)).toBe(10);
    expect(niceMax(130)).toBe(200);
    expect(niceMax(240_000)).toBe(250_000);
    expect(niceMax(410_000)).toBe(500_000);
    expect(niceMax(1000)).toBe(1000);
  });
});
