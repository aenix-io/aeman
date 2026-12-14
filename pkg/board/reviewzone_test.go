package board

import (
	"encoding/json"
	"os"
	"testing"
)

// TestTheReviewZoneMatchesTheSharedFixture is R8 on the table web/src shares
// (reviewzone.test.ts): a planned (green) task is reviewed in green, every
// other task in the reviewer's unplanned band.
func TestTheReviewZoneMatchesTheSharedFixture(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("testdata/review_zone.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		Cases []struct {
			Task   ZoneKey `json:"task"`
			Review ZoneKey `json:"review"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(data, &fx); err != nil {
		t.Fatal(err)
	}
	if len(fx.Cases) == 0 {
		t.Fatal("the fixture has no cases")
	}
	for _, tc := range fx.Cases {
		if got := ReviewZone(tc.Task); got != tc.Review {
			t.Errorf("ReviewZone(%q) = %q, want %q", tc.Task, got, tc.Review)
		}
	}
}
