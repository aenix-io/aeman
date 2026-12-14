package board

// ReviewZone is the band a review card stands in, read off the band of the
// task it reviews (R8, amended 2026-12-14): the review of PLANNED (green)
// work is planned too, in green, and the review of URGENT (red) work is
// urgent too, in red — the work cannot move on until it is reviewed. Any
// other task's review lands in the reviewer's UNPLANNED (yellow) band: work
// that turned up during their day. Mirrored by web/src/reviewzone.ts on
// testdata/review_zone.json.
func ReviewZone(task ZoneKey) ZoneKey {
	switch task {
	case ZoneGreen, ZoneRed:
		return task
	}
	return ZoneYellow
}
