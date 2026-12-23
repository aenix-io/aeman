// Where the plan of a day board is cut: after the first few tasks counted
// from the top of the planned (gray) band down, on into the nice-to-have
// (green) one when the planned band holds fewer. The Me board folds
// everything below the cut away behind an arrow until it is asked for; the
// Team board shows everything and draws three dots there, in each person's column.

import type { ZoneKey } from "./providers/types";

/** How many tasks stand above the cut. */
export const PLAN_SHOWN = 4;

/** The bands the count runs through, top to bottom. */
export const PLAN_ZONES: readonly ZoneKey[] = ["gray", "green"];

export interface Cut {
  /** The band the cut is in: the one of the last task above it. */
  band: number;
  /** The index in that band of the first row below the cut — its length when
   *  the band ends there and only the next ones are below. An unfolded
   *  parent's subtasks stay on its side. */
  at: number;
  /** How many tasks are below it in all the bands, subtasks not counted. */
  below: number;
}

/** foldFrom is where the fold at a cut begins: at the first row below it, in
 *  that row's own band — the next one when the cut's band ends there. */
export function foldFrom(bands: readonly (readonly unknown[])[], cut: Cut): Cut {
  let { band, at } = cut;
  while (at >= bands[band].length && band < bands.length - 1) {
    band++;
    at = 0;
  }
  return { ...cut, band, at };
}

/** cutAfter cuts the bands' rows after their first `limit` tasks; null when
 *  they hold no more than that. */
export function cutAfter<T>(bands: readonly (readonly T[])[], limit: number, nested: (row: T) => boolean): Cut | null {
  let tasks = 0;
  let cut: { band: number; at: number } | null = null;
  bands.forEach((rows, band) =>
    rows.forEach((r, i) => {
      if (!nested(r)) {
        tasks++;
      }
      if (tasks === limit) {
        cut = { band, at: i + 1 };
      }
    }),
  );
  return cut && tasks > limit ? { ...(cut as { band: number; at: number }), below: tasks - limit } : null;
}
