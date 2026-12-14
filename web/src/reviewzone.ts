import type { ZoneKey } from "./providers/types";

/** reviewZone is the band a review card stands in, read off the band of the
 *  task it reviews — mirrors board.ReviewZone on the shared table
 *  pkg/board/testdata/review_zone.json (R8): a task the team PLANNED (green)
 *  is reviewed as planned work, in green; any other task's review lands in
 *  the reviewer's UNPLANNED (yellow) band — an urgent task's review is not
 *  the reviewer's emergency. */
export function reviewZone(task: ZoneKey | undefined | null): ZoneKey {
  return task === "green" ? "green" : "yellow";
}
