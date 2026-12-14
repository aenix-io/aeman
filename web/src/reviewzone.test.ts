import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";

import type { ZoneKey } from "./providers/types";
import { reviewZone } from "./reviewzone";

// R8 on the table pkg/board shares (TestTheReviewZoneMatchesTheSharedFixture).
describe("the band a review card stands in (shared fixture)", () => {
  const fixture = JSON.parse(
    readFileSync(fileURLToPath(new URL("../../pkg/board/testdata/review_zone.json", import.meta.url)), "utf8"),
  ) as { cases: { task: string; review: ZoneKey }[] };
  it.each(fixture.cases.map((c) => [c.task || "(none)", c] as const))("a task in %s", (_name, c) => {
    expect(reviewZone((c.task || undefined) as ZoneKey | undefined)).toBe(c.review);
  });
});
