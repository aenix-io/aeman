import { describe, expect, it, vi } from "vitest";

import { SalesError, isNoAccess, isPipedriveOff, normalizeProgress, normalizeState, problemOf, request } from "./api";
import { salesState } from "./fixture";
import type { Progress, SalesState } from "./types";

function respond(status: number, body: string, statusText = ""): typeof fetch {
  return vi.fn(async () => new Response(body, { status, statusText })) as unknown as typeof fetch;
}

// Errors are problem+json ({title, detail, code}); the toast shows `detail`,
// and two codes change what a screen draws instead of a toast.
describe("problemOf", () => {
  it("reads title, detail and code from a problem body", () => {
    const e = problemOf(422, "Unprocessable", JSON.stringify({ title: "Invalid", detail: "name is required", code: "invalid" }));
    expect(e).toMatchObject({ status: 422, title: "Invalid", detail: "name is required", code: "invalid" });
    expect(e.message).toBe("name is required");
  });

  it("falls back to the title when the problem has no detail", () => {
    expect(problemOf(409, "Conflict", JSON.stringify({ title: "Already pushed" })).detail).toBe("Already pushed");
  });

  it("uses a non-JSON body as the detail, and the status line when the body is empty", () => {
    expect(problemOf(502, "Bad Gateway", "upstream down").detail).toBe("upstream down");
    expect(problemOf(500, "Internal Server Error", "").detail).toBe("Internal Server Error");
  });
});

describe("request", () => {
  it("sends JSON and returns the parsed answer", async () => {
    const f = vi.fn(async () => new Response(JSON.stringify({ id: "t1" }), { status: 201 }));
    const out = await request<{ id: string }>("POST", "/api/sales/touches", { kind: "like" }, f as unknown as typeof fetch);
    expect(out).toEqual({ id: "t1" });
    const [path, init] = f.mock.calls[0] as unknown as [string, RequestInit];
    expect(path).toBe("/api/sales/touches");
    expect(init.method).toBe("POST");
    expect(init.body).toBe('{"kind":"like"}');
    expect((init.headers as Record<string, string>)["Content-Type"]).toBe("application/json");
  });

  it("accepts an empty success body (a delete)", async () => {
    await expect(request("DELETE", "/x", undefined, respond(200, ""))).resolves.toBeUndefined();
  });

  it("throws a SalesError for a failed answer", async () => {
    await expect(request("GET", "/x", undefined, respond(403, '{"title":"Forbidden","detail":"no seat"}'))).rejects.toMatchObject({
      status: 403,
      detail: "no seat",
    });
  });

  it("turns a network failure into a SalesError too", async () => {
    const f = vi.fn(async () => {
      throw new TypeError("Failed to fetch");
    }) as unknown as typeof fetch;
    await expect(request("GET", "/x", undefined, f)).rejects.toMatchObject({ status: 0, code: "network" });
  });
});

describe("the answers that change a screen", () => {
  it("403 and 404 on the state mean no sales seat", () => {
    expect(isNoAccess(new SalesError(403, "", "", ""))).toBe(true);
    expect(isNoAccess(new SalesError(404, "", "", ""))).toBe(true);
    expect(isNoAccess(new SalesError(500, "", "", ""))).toBe(false);
  });

  it("409/412 with pipedriveNotConfigured mean Pipedrive is not connected; the code is required", () => {
    expect(isPipedriveOff(new SalesError(412, "", "", "pipedriveNotConfigured"))).toBe(true);
    expect(isPipedriveOff(new SalesError(409, "", "", "pipedriveNotConfigured"))).toBe(true);
    expect(isPipedriveOff(new SalesError(409, "", "", "conflict"))).toBe(false);
    expect(isPipedriveOff(new SalesError(500, "", "", "pipedriveNotConfigured"))).toBe(false);
  });
});

// A list the server leaves out or sends as null must not crash a screen.
describe("normalizeState", () => {
  it("turns missing and null lists into empty ones", () => {
    const base = salesState();
    const raw = {
      ...base,
      signals: null,
      events: undefined,
      companies: [{ ...base.companies[0], attention: null }],
      people: [{ ...base.people[0], attention: undefined, offer_reasons: null }],
      today: { ...base.today, quiet: null, offers: [{ person_id: "p3", reasons: null }] },
      settings: { ...base.settings, weekly_targets: undefined },
    } as unknown as SalesState;
    const s = normalizeState(raw);
    expect(s.signals).toEqual([]);
    expect(s.events).toEqual([]);
    expect(s.companies[0].attention).toEqual([]);
    expect(s.people[0].attention).toEqual([]);
    expect(s.people[0].offer_reasons).toEqual([]);
    expect(s.today.quiet).toEqual([]);
    expect(s.today.offers[0].reasons).toEqual([]);
    expect(s.settings.weekly_targets.touches).toBe(0);
  });

  it("keeps what the server sent", () => {
    const s = normalizeState(salesState());
    expect(s.companies.map((c) => c.attention)).toEqual(salesState().companies.map((c) => c.attention));
  });
});

describe("normalizeProgress", () => {
  it("fills missing lists and a week's missing activity", () => {
    const p = normalizeProgress({ segment: "", weeks: [{ week_start: "2026-11-30", people: {}, companies: null, activity: { offers: 2 }, advanced: 1 }], now: { by_stage: null }, pace: null, movers: undefined } as unknown as Progress);
    expect(p.pace).toEqual([]);
    expect(p.movers).toEqual([]);
    expect(p.weeks[0].activity.offers).toBe(2);
    expect(p.weeks[0].activity.meetings).toBe(0);
    expect(p.weeks[0].companies).toEqual({});
  });
});
