import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { SalesProvider } from "../context";
import { salesCtx, salesState } from "../fixture";
import { TodayScreen } from "./Today";

function draw(state = salesState()) {
  return renderToStaticMarkup(
    <SalesProvider value={salesCtx(state)}>
      <TodayScreen />
    </SalesProvider>,
  );
}

// Today answers "what do I do now": how far today's batch has got, the batch
// in the server's order with each company's two passes and its people, and
// the three lists — every one of them drawn from what the server derived.
describe("the Today screen", () => {
  it("counts a batch company as passed when either pass is dated today", () => {
    // Acme was researched today, Beta's people were checked today, Gamma neither.
    expect(draw()).toContain("2 of 3");
  });

  it("draws the batch in the server's order, each company linked to its dossier", () => {
    const html = draw();
    const acme = html.indexOf('href="/sales/companies/c1"');
    const beta = html.indexOf('href="/sales/companies/c2"');
    const gamma = html.indexOf('href="/sales/companies/c3"');
    expect(acme).toBeGreaterThan(-1);
    expect(acme).toBeLessThan(beta);
    expect(beta).toBeLessThan(gamma);
  });

  it("marks today's research with the agent's note, and offers the people pass as a button only where it is open", () => {
    const html = draw();
    expect(html).toContain("✓ Research");
    expect(html).toContain("Raised a Series B; hiring platform engineers.");
    expect(html).toContain("✓ People checked");
    // Acme and Gamma still need the people pass.
    expect(html.match(/>People checked<\/button>/g)).toHaveLength(2);
  });

  it("names every stage in text next to its colour", () => {
    const html = draw();
    expect(html).toContain("sales-stage-person-ready");
    expect(html).toMatch(/sales-stage-person-ready"><span class="sales-chip-dot" aria-hidden="true"><\/span>Ready</);
    expect(html).toMatch(/sales-stage-company-warming"><span class="sales-chip-dot" aria-hidden="true"><\/span>Warming</);
  });

  it("lists who is ready to connect with a one-press 'Request sent'", () => {
    const html = draw();
    const ready = html.slice(html.indexOf('aria-label="Ready to connect"'), html.indexOf('aria-label="Reasons to write"'));
    expect(ready).toContain("Anna Berg");
    expect(ready).toContain("Request sent");
  });

  it("lists the reasons to write per person with 'Offer sent'", () => {
    const html = draw();
    const offers = html.slice(html.indexOf('aria-label="Reasons to write"'), html.indexOf('aria-label="Invite as a guest"'));
    expect(offers).toContain("Bob Ito");
    expect(offers).toContain("Talk at KubeCon");
    expect(offers).toContain("Offer sent");
  });

  it("shows who went quiet, how long, who touched them last, with the quick log", () => {
    const html = draw();
    const quiet = html.slice(html.indexOf('aria-label="Gone quiet"'));
    expect(quiet).toContain("Bob Ito");
    expect(quiet).toContain('<span class="sales-quiet-stale" title="Gone quiet">20 d</span>');
    expect(quiet).toContain("kvaps");
    expect(quiet).toContain(">Log</button>");
  });

  it("lists who to invite as a guest with a one-press 'Invited to the podcast'", () => {
    const html = draw();
    const guests = html.slice(html.indexOf('aria-label="Invite as a guest"'), html.indexOf('aria-label="Gone quiet"'));
    expect(guests).toContain("Bob Ito");
    expect(guests).toContain("Invited to the podcast");
    expect(guests).not.toContain("Anna Berg");
  });

  it("says plainly when nothing is waiting", () => {
    const s = salesState();
    const html = draw({ ...s, today: { ...s.today, batch: [], ready: [], offers: [], quiet: [] } });
    expect(html).toContain("No companies are due today.");
    expect(html).toContain("Nobody is ready to connect.");
    expect(html).toContain("No reasons to write today.");
    expect(html).toContain("Nobody has gone quiet.");
  });

  it("hides every write control from an account that may only read", () => {
    const html = draw({ ...salesState(), can_write: false });
    expect(html).not.toContain(">Log</button>");
    expect(html).not.toContain("Request sent");
    expect(html).not.toContain("Offer sent");
    expect(html).not.toContain(">People checked</button>");
    expect(html).toContain("Anna Berg");
  });

  it("links each person's LinkedIn in a new tab", () => {
    expect(draw()).toContain('href="https://www.linkedin.com/in/anna" target="_blank" rel="noopener noreferrer"');
  });
});
