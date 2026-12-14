package board

// ReviewZone is the band a review card stands in, read off the band of the
// task it reviews (R8, amended 2026-12-14): a task the team PLANNED (green)
// is reviewed as planned work, in green; any other task's review lands in the
// reviewer's UNPLANNED (yellow) band. Inheriting every band put an urgent
// task's RED review on somebody else's board, and for the reviewer an urgent
// review is still work that turned up during their day, not their emergency.
// Mirrored by web/src/reviewzone.ts on testdata/review_zone.json.
func ReviewZone(task ZoneKey) ZoneKey {
	if task == ZoneGreen {
		return ZoneGreen
	}
	return ZoneYellow
}
