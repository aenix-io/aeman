import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { SalesProvider } from "../context";
import { salesCtx, salesState } from "../fixture";
import type { Route } from "../routes";
import { MapPanel, MapScreen } from "./Map";

function draw(query: Route["query"] = {}, state = salesState()) {
  return renderToStaticMarkup(
    <SalesProvider value={salesCtx(state, { view: "map", query })}>
      <MapScreen />
    </SalesProvider>,
  );
}

// The Map draws every active company as a constellation: the company in the
// middle, its people as dots around it; colour for stage, a ring for what is
// wanted — and the words for both, so colour never carries anything alone.
describe("the Map screen", () => {
  it("draws Dream 100 by default, attention first, never a parked company", () => {
    const html = draw();
    const delta = html.indexOf('aria-label="Delta Compute"');
    const acme = html.indexOf('aria-label="Acme Cloud"');
    const gamma = html.indexOf('aria-label="Gamma Hosting"');
    expect(delta).toBeGreaterThan(-1);
    // push before news before research
    expect(delta).toBeLessThan(acme);
    expect(acme).toBeLessThan(gamma);
    expect(html).not.toContain('aria-label="Beta Systems"');
    expect(html).not.toContain("Parked Co");
  });

  it("names the company's ring in words under it", () => {
    const html = draw();
    expect(html).toContain("sales-attn-company-push");
    expect(html).toContain("push to Pipedrive");
    expect(html).toContain("news to act on");
    expect(html).toContain("research due");
  });

  it("draws a dot per current person, focusable, with stage and attention in its label", () => {
    const html = draw();
    expect(html.match(/class="sales-map-dot /g)).toHaveLength(14 + 2);
    expect(html).toContain('aria-label="Anna Berg, CTO, Ready, ready to connect. Next: Send a connection request"');
    expect(html).toContain('tabindex="0"');
  });

  it("marks guests and invited guests on their dots", () => {
    expect(draw()).toContain("sales-map-guest");
  });

  it("takes every segment and narrows to attention on request", () => {
    expect(draw({ segment: "all" })).toContain('aria-label="Beta Systems"');
    const only = draw({ segment: "all", attn: "1" });
    expect(only).toContain('aria-label="Beta Systems"');
    expect(only).toContain("need attention");
  });

  it("shows initials until a real logo has loaded, and for a company without a domain", () => {
    const html = draw();
    expect(html).toContain(">GH</text>");
    expect(html).toContain(">AC</text>");
  });

  it("has a legend with the guest stage and every ring", () => {
    const html = draw();
    expect(html).toContain("sales-mapst-guest");
    expect(html).toContain("invite as a guest");
    expect(html).toContain("gone quiet");
  });

  it("says so when nothing matches", () => {
    const s = salesState();
    expect(draw({ attn: "1" }, { ...s, companies: s.companies.map((c) => ({ ...c, attention: [] })) })).toContain("No company needs attention.");
  });
});

describe("the map's company panel", () => {
  function panel(id = "c1", state = salesState()) {
    const ctx = salesCtx(state, { view: "map", query: {} });
    return renderToStaticMarkup(
      <SalesProvider value={ctx}>
        <MapPanel company={ctx.companies.get(id)!} onClose={() => {}} />
      </SalesProvider>,
    );
  }

  it("sums the company up with its actions", () => {
    const html = panel();
    expect(html).toContain("Acme Cloud summary");
    expect(html).toContain("news to act on");
    expect(html).toContain("Acme Cloud raises Series B");
    expect(html).toContain("Open dossier");
    expect(html).toContain(">People checked</button>");
    expect(html).toContain(">Log company touch</button>");
  });

  it("lists its people by attention with a quick log each", () => {
    const html = panel();
    expect(html.indexOf("Anna Berg")).toBeLessThan(html.indexOf("Arno Diaz"));
    expect(html.match(/>Log<\/button>/g)).toHaveLength(2);
  });

  it("hides the write actions from a reader", () => {
    const html = panel("c1", { ...salesState(), can_write: false });
    expect(html).not.toContain("People checked");
    expect(html).not.toContain("Log company touch");
    expect(html).toContain("Open dossier");
  });
});
