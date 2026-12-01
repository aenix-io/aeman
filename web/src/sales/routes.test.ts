import { describe, expect, it } from "vitest";

import { dealUrl, isSalesPath, parseRoute, routeHref, TABS, tabOf, withQuery } from "./routes";

// The module's address is its state: every screen and every filter lives in
// /sales/... and its query string, so a view can be linked and the back
// button walks the screens.
describe("parseRoute", () => {
  it("reads /sales (and /sales/) as Today", () => {
    expect(parseRoute("/sales", "")).toEqual({ view: "today", query: {} });
    expect(parseRoute("/sales/", "")).toEqual({ view: "today", query: {} });
  });

  it("reads every list screen by its name", () => {
    for (const view of ["map", "progress", "companies", "people", "signals", "alumni", "pipeline", "import", "settings"]) {
      expect(parseRoute(`/sales/${view}`, "").view).toBe(view);
    }
  });

  it("reads a dossier as the list's name plus the id", () => {
    expect(parseRoute("/sales/companies/01JABC", "")).toEqual({ view: "company", id: "01JABC", query: {} });
    expect(parseRoute("/sales/people/01JXYZ/", "")).toEqual({ view: "person", id: "01JXYZ", query: {} });
  });

  it("decodes an id that needed escaping", () => {
    expect(parseRoute("/sales/people/a%20b", "").id).toBe("a b");
  });

  it("carries the filters of the query string", () => {
    expect(parseRoute("/sales/companies", "?segment=dream100&quiet=1").query).toEqual({
      segment: "dream100",
      quiet: "1",
    });
  });

  it("falls back to Today for an address it does not know rather than an empty page", () => {
    expect(parseRoute("/sales/nope", "").view).toBe("today");
    expect(parseRoute("/sales/signals/123", "").view).toBe("today");
  });
});

describe("routeHref", () => {
  it("builds the address back from a route", () => {
    expect(routeHref({ view: "today", query: {} })).toBe("/sales");
    expect(routeHref({ view: "people", query: {} })).toBe("/sales/people");
    expect(routeHref({ view: "company", id: "01JABC", query: {} })).toBe("/sales/companies/01JABC");
  });

  it("drops empty filters from the query string", () => {
    expect(routeHref({ view: "companies", query: { segment: "dream100", stage: "" } })).toBe(
      "/sales/companies?segment=dream100",
    );
  });

  it("round-trips through parseRoute", () => {
    const href = routeHref({ view: "signals", query: { category: "appearance", period: "30" } });
    const [path, search] = href.split("?");
    expect(parseRoute(path, `?${search}`)).toEqual({
      view: "signals",
      query: { category: "appearance", period: "30" },
    });
  });

  it("escapes an id with odd characters", () => {
    expect(routeHref({ view: "person", id: "a b", query: {} })).toBe("/sales/people/a%20b");
  });
});

describe("withQuery", () => {
  it("sets and clears filters without touching the others", () => {
    const r = { view: "people" as const, query: { stage: "ready", role: "champion" } };
    expect(withQuery(r, { stage: "", q: "anna" }).query).toEqual({ role: "champion", q: "anna" });
  });
});

describe("TABS", () => {
  it("puts Map and Progress right after Today", () => {
    expect(TABS.slice(0, 4).map((t) => t.tab)).toEqual(["today", "map", "progress", "companies"]);
  });
});

describe("tabOf", () => {
  it("lights the list's tab while one of its dossiers is open", () => {
    expect(tabOf("company")).toBe("companies");
    expect(tabOf("person")).toBe("people");
    expect(tabOf("pipeline")).toBe("pipeline");
  });
});

describe("isSalesPath", () => {
  it("claims /sales and everything under it, not a lookalike", () => {
    expect(isSalesPath("/sales")).toBe(true);
    expect(isSalesPath("/sales/people/1")).toBe(true);
    expect(isSalesPath("/salesforce")).toBe(false);
    expect(isSalesPath("/")).toBe(false);
  });
});

describe("dealUrl", () => {
  it("joins the account's address and the deal id, with or without a trailing slash", () => {
    expect(dealUrl("https://acme.pipedrive.com", 42)).toBe("https://acme.pipedrive.com/deal/42");
    expect(dealUrl("https://acme.pipedrive.com/", 42)).toBe("https://acme.pipedrive.com/deal/42");
  });

  it("is nothing without an address or a deal", () => {
    expect(dealUrl(undefined, 42)).toBeUndefined();
    expect(dealUrl("https://acme.pipedrive.com", undefined)).toBeUndefined();
  });
});
