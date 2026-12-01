import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { SalesProvider } from "../context";
import { pipelineReport, salesCtx } from "../fixture";
import { PipelineView } from "./Pipeline";

function draw(report = pipelineReport()) {
  return renderToStaticMarkup(
    <SalesProvider value={salesCtx(undefined, { view: "pipeline", query: {} })}>
      <PipelineView report={report} />
    </SalesProvider>,
  );
}

// The Pipeline tab draws the server's report: compact money in the report
// currency with the exact amount in the title, the change against the earlier
// period signed, four charts with a table view each, and the deal lists.
describe("the Pipeline screen", () => {
  it("leads with the open pipeline, compact, the exact value in its title", () => {
    const html = draw();
    expect(html).toContain('title="€1,234,567">€1.2M</span>');
    expect(html).toContain("18 deals");
  });

  it("signs the change against thirty days ago and against the previous thirty days", () => {
    const html = draw();
    expect(html).toContain("▲ +20% vs 30 d ago");
    expect(html).toContain("▼ −15% vs previous 30 d");
  });

  it("reads the win rate as a percent and the days to win as a whole number", () => {
    const html = draw();
    expect(html).toContain(">42%<");
    expect(html).toContain(">48<");
  });

  it("shows a dash for a rate that has nothing to rest on", () => {
    const r = pipelineReport();
    const html = draw({ ...r, totals: { ...r.totals, win_rate_90d: null, avg_days_to_win: null } });
    expect(html).toContain('<span class="sales-tile-label">Win rate, 90 d</span><span class="sales-tile-value">—</span>');
  });

  it("names currencies counted at par in one line under the tiles", () => {
    expect(draw()).toContain("Counted at par, no rate in the FX table: GBP.");
    expect(draw(pipelineReport({ unknown_currencies: [] }))).not.toContain("Counted at par");
  });

  it("draws a chart per pipeline and the three time charts, each as SVG", () => {
    const html = draw();
    for (const title of ["Platform deals", "New pipeline per week", "Won and lost per month", "Forecast by close month"]) {
      expect(html).toContain(`aria-label="${title}"`);
    }
    expect(html.match(/<svg /g)?.length).toBeGreaterThanOrEqual(4);
  });

  it("gives the two-series charts a legend and the one-series charts none", () => {
    const html = draw();
    expect(html.match(/class="sales-legend"/g)).toHaveLength(2);
    expect(html).toContain("Won</li>");
    expect(html).toContain("Weighted</li>");
  });

  it("names the forecast's buckets in words", () => {
    const html = draw();
    expect(html).toContain(">Overdue<");
    expect(html).toContain(">Dec 2026<");
    expect(html).toContain(">No date<");
  });

  it("makes every mark reachable by keyboard with its exact value", () => {
    expect(draw()).toContain('aria-label="Proposal sent: €634,567, 6 deals, weighted €317,283 at 50%"');
  });

  it("lists the lost deals with their reasons and links a deal from this module to its company", () => {
    const html = draw();
    expect(html).toContain("Chose a hyperscaler");
    expect(html).toContain('href="/sales/companies/c1"');
    expect(html).toContain("No open deal is past its close date.");
  });
});
