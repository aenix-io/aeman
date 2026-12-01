import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { SalesProvider } from "../context";
import { progress, salesCtx } from "../fixture";
import { ProgressView } from "./Progress";

function draw(p = progress()) {
  return renderToStaticMarkup(
    <SalesProvider value={salesCtx(undefined, { view: "progress", query: {} })}>
      <ProgressView progress={p} />
    </SalesProvider>,
  );
}

// Progress draws the server's report: the funnel now, this week's pace
// against the targets with the expected-by-today mark, the weekly charts
// (each with a table view) and who moved up.
describe("the Progress screen", () => {
  it("draws the funnel with counts and shares of the total", () => {
    const html = draw();
    expect(html).toContain("In conversation");
    expect(html).toContain("<strong>22</strong> <span class=\"sales-muted\">55%</span>");
    expect(html).toContain("On research schedule");
    expect(html).toContain(">31</strong> of 40");
  });

  it("says ahead or behind against what was expected by today", () => {
    const html = draw();
    expect(html).toContain('aria-label="26 of 40, 16 expected by today"');
    expect(html).toContain("▲ ahead");
    expect(html).toContain("▼ behind");
    expect(html).toContain("Guest invitations");
  });

  it("stacks the nine person stages, guest included, with a legend and a table toggle", () => {
    const html = draw();
    expect(html).toContain("People by stage");
    expect(html).toContain("sales-sfill-guest");
    expect(html.match(/>Table<\/button>/g)?.length).toBeGreaterThanOrEqual(8);
  });

  it("charts every weekly activity on its own", () => {
    const html = draw();
    for (const t of ["Our touches", "Their reactions", "Connections", "Offers", "Meetings", "Moved up a stage"]) {
      expect(html).toContain(t);
    }
  });

  it("lists who moved up this week, from and to", () => {
    const html = draw();
    const list = html.slice(html.indexOf('aria-label="Moved up this week"'));
    expect(list).toContain("Anna Berg");
    expect(list).toContain("sales-stage-person-guest");
  });

  it("copes with an empty report", () => {
    const p = progress();
    const html = draw({ ...p, weeks: [], pace: [], movers: [] });
    expect(html).toContain("No weekly targets set.");
    expect(html).toContain("Nobody moved up this week yet.");
  });
});
