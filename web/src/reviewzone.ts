import type { ZoneKey } from "./providers/types";

/** reviewZone is the band a review card stands in, read off the band of the
 *  task it reviews — mirrors board.ReviewZone on the shared table
 *  pkg/board/testdata/review_zone.json (R8): the review of planned (green)
 *  work is planned too, the review of urgent (red) work is urgent too, and
 *  any other task's review lands in the reviewer's unplanned (yellow) band. */
export function reviewZone(task: ZoneKey | undefined | null): ZoneKey {
  return task === "green" || task === "red" ? task : "yellow";
}
