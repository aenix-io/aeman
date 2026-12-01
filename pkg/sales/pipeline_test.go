package sales

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// reportNow is a Sunday, so the week rule (weeks start Monday) is tested on
// its awkward end: the current week began six days ago, not today.
var reportNow = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

// pdt formats a moment the way Pipedrive sends it.
func pdt(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05") }

// ago is reportNow minus d days.
func ago(days float64) time.Time {
	return reportNow.Add(-time.Duration(days * float64(24*time.Hour)))
}

func prob(p float64) *float64 { return &p }

func reportSettings() Settings {
	return Settings{Currency: "USD", FX: map[string]float64{"EUR": 2}}
}

var (
	rpPipelines = []PDPipeline{{ID: 2, Name: "Partners"}, {ID: 1, Name: "Direct"}}
	rpStages    = []PDStage{
		{ID: 12, PipelineID: 1, Name: "Proposal", Order: 2, Probability: 50},
		{ID: 11, PipelineID: 1, Name: "Qualified", Order: 1, Probability: 10},
		{ID: 21, PipelineID: 2, Name: "Intro", Order: 1, Probability: 20},
	}
)

func build(deals []PDDeal) Report {
	return BuildReport(rpPipelines, rpStages, deals, reportSettings(), reportNow, nil, nil)
}

func TestBuildReportEmptyInputGivesEmptyArraysAndNilRates(t *testing.T) {
	r := BuildReport(nil, nil, nil, reportSettings(), reportNow, nil, nil)
	if r.Totals.WinRate90d != nil || r.Totals.AvgDaysToWin != nil {
		t.Fatalf("rates must be nil with nothing closed: %+v", r.Totals)
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"pipelines", "moved", "lost_recent", "overdue", "from_sales"} {
		if !strings.Contains(string(b), `"`+k+`":[]`) {
			t.Errorf("%s must be an empty JSON array, got %s", k, b)
		}
	}
	if len(r.Weekly) != 12 || len(r.Monthly) != 6 || len(r.Forecast) != 9 {
		t.Fatalf("the time axes are fixed even when empty: weeks %d months %d forecast %d", len(r.Weekly), len(r.Monthly), len(r.Forecast))
	}
	if r.GeneratedAt != reportNow.Format(time.RFC3339) || r.Currency != "USD" {
		t.Fatalf("header: %q %q", r.GeneratedAt, r.Currency)
	}
	if r.UnknownCurrencies != nil {
		t.Fatalf("no unknown currency expected: %v", r.UnknownCurrencies)
	}
}

func TestBuildReportDeletedDealsAreIgnoredEverywhere(t *testing.T) {
	deleted := PDDeal{ID: 9, Status: "deleted", Value: 100, Currency: "XXX", PipelineID: 1, StageID: 11,
		AddTime: pdt(ago(1)), StageChangeTime: pdt(ago(1)), ExpectedCloseDate: "2026-01-01"}
	r := BuildReport(rpPipelines, rpStages, []PDDeal{deleted}, reportSettings(), reportNow,
		map[int64]string{9: "c1"}, nil)
	if r.Totals != (ReportTotals{}) {
		t.Fatalf("totals must not see a deleted deal: %+v", r.Totals)
	}
	if len(r.Moved)+len(r.Overdue)+len(r.FromSales) != 0 || r.UnknownCurrencies != nil {
		t.Fatalf("lists must not see a deleted deal: %+v", r)
	}
	if r.Weekly[len(r.Weekly)-1].Count != 0 {
		t.Fatal("weekly must not count a deleted deal")
	}
}

func TestBuildReportProbability(t *testing.T) {
	cases := []struct {
		name     string
		deal     PDDeal
		weighted float64
	}{
		{"stage probability when the deal has none", PDDeal{Value: 1000, StageID: 12}, 500},
		{"the deal's own probability overrides the stage", PDDeal{Value: 1000, StageID: 12, Probability: prob(80)}, 800},
		{"an explicit zero overrides too", PDDeal{Value: 1000, StageID: 12, Probability: prob(0)}, 0},
		{"converted before weighting", PDDeal{Value: 1000, Currency: "EUR", StageID: 11}, 200},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.deal.ID, c.deal.Status, c.deal.PipelineID = 1, "open", 1
			r := build([]PDDeal{c.deal})
			if r.Totals.WeightedValue != c.weighted {
				t.Fatalf("weighted = %v, want %v", r.Totals.WeightedValue, c.weighted)
			}
		})
	}
}

func TestBuildReportCurrency(t *testing.T) {
	deals := []PDDeal{
		{ID: 1, Status: "open", Value: 100, Currency: "EUR"}, // 200 by the rate
		{ID: 2, Status: "open", Value: 100, Currency: "USD"}, // the report currency
		{ID: 3, Status: "open", Value: 100, Currency: ""},    // empty means the report currency
		{ID: 4, Status: "open", Value: 100, Currency: "JPY"}, // no rate: at par, flagged
		{ID: 5, Status: "won", Value: 100, Currency: "AUD"},  // flagged whatever the status
		{ID: 6, Status: "open", Value: 100, Currency: "JPY"}, // listed once
	}
	r := build(deals)
	if r.Totals.OpenValue != 600 {
		t.Fatalf("open value = %v, want 600 (the won deal is not open)", r.Totals.OpenValue)
	}
	if !reflect.DeepEqual(r.UnknownCurrencies, []string{"AUD", "JPY"}) {
		t.Fatalf("unknown currencies = %v, want sorted unique [AUD JPY]", r.UnknownCurrencies)
	}
}

func TestBuildReportThirtyDayWindows(t *testing.T) {
	cases := []struct {
		name                     string
		deal                     PDDeal
		new30, prev30, won, lost int
	}{
		{"added exactly 30 days ago is new", PDDeal{Status: "open", AddTime: pdt(ago(30))}, 1, 0, 0, 0},
		{"added a second earlier is the previous window", PDDeal{Status: "open", AddTime: pdt(ago(30).Add(-time.Second))}, 0, 1, 0, 0},
		{"added exactly 60 days ago is the previous window", PDDeal{Status: "open", AddTime: pdt(ago(60))}, 0, 1, 0, 0},
		{"added 61 days ago is neither", PDDeal{Status: "open", AddTime: pdt(ago(61))}, 0, 0, 0, 0},
		{"new counts any status", PDDeal{Status: "lost", AddTime: pdt(ago(2)), LostTime: pdt(ago(1))}, 1, 0, 0, 1},
		{"won exactly 30 days ago counts", PDDeal{Status: "won", AddTime: pdt(ago(90)), WonTime: pdt(ago(30))}, 0, 0, 1, 0},
		{"won 31 days ago does not", PDDeal{Status: "won", AddTime: pdt(ago(90)), WonTime: pdt(ago(31))}, 0, 0, 0, 0},
		{"lost 31 days ago does not", PDDeal{Status: "lost", AddTime: pdt(ago(90)), LostTime: pdt(ago(31))}, 0, 0, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.deal.ID, c.deal.Value = 1, 10
			tt := build([]PDDeal{c.deal}).Totals
			got := [4]int{tt.New30dCount, tt.NewPrev30dCount, tt.Won30dCount, tt.Lost30dCount}
			want := [4]int{c.new30, c.prev30, c.won, c.lost}
			if got != want {
				t.Fatalf("new/prev/won/lost = %v, want %v", got, want)
			}
			if tt.New30dValue != float64(c.new30*10) || tt.Won30dValue != float64(c.won*10) {
				t.Fatalf("values do not follow counts: %+v", tt)
			}
		})
	}
}

func TestBuildReportOpenValueThirtyDaysAgo(t *testing.T) {
	cases := []struct {
		name    string
		deal    PDDeal
		counted bool
	}{
		{"open and added before the cut", PDDeal{Status: "open", AddTime: pdt(ago(40))}, true},
		{"won after the cut was still open then", PDDeal{Status: "won", AddTime: pdt(ago(40)), WonTime: pdt(ago(10))}, true},
		{"won exactly at the cut was still open then", PDDeal{Status: "won", AddTime: pdt(ago(40)), WonTime: pdt(ago(30))}, true},
		{"lost before the cut was already closed", PDDeal{Status: "lost", AddTime: pdt(ago(40)), LostTime: pdt(ago(35))}, false},
		{"won before the cut was already closed", PDDeal{Status: "won", AddTime: pdt(ago(40)), WonTime: pdt(ago(31))}, false},
		{"added after the cut did not exist then", PDDeal{Status: "open", AddTime: pdt(ago(10))}, false},
		{"no add time cannot be placed", PDDeal{Status: "open"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.deal.ID, c.deal.Value = 1, 10
			got := build([]PDDeal{c.deal}).Totals.OpenValue30dAgo
			if (got == 10) != c.counted {
				t.Fatalf("open value 30d ago = %v, counted want %v", got, c.counted)
			}
		})
	}
}

func TestBuildReportWinRateAndDaysToWin(t *testing.T) {
	deals := []PDDeal{
		{ID: 1, Status: "won", AddTime: pdt(ago(20)), WonTime: pdt(ago(10))},   // 10 days
		{ID: 2, Status: "won", AddTime: pdt(ago(150)), WonTime: pdt(ago(120))}, // 30 days, outside 90 but inside 180
		{ID: 3, Status: "won", AddTime: pdt(ago(300)), WonTime: pdt(ago(200))}, // outside 180
		{ID: 4, Status: "lost", AddTime: pdt(ago(50)), LostTime: pdt(ago(40))},
		{ID: 5, Status: "lost", AddTime: pdt(ago(50)), LostTime: pdt(ago(30))},
		{ID: 6, Status: "lost", AddTime: pdt(ago(200)), LostTime: pdt(ago(100))}, // outside 90
		{ID: 7, Status: "open", AddTime: pdt(ago(5))},
	}
	tt := build(deals).Totals
	if tt.WinRate90d == nil || fmt.Sprintf("%.4f", *tt.WinRate90d) != "0.3333" {
		t.Fatalf("win rate over 90 days = %v, want 1/3", tt.WinRate90d)
	}
	if tt.AvgDaysToWin == nil || *tt.AvgDaysToWin != 20 {
		t.Fatalf("avg days to win over 180 days = %v, want 20", tt.AvgDaysToWin)
	}
	only := build([]PDDeal{{ID: 1, Status: "lost", AddTime: pdt(ago(5)), LostTime: pdt(ago(1))}}).Totals
	if only.WinRate90d == nil || *only.WinRate90d != 0 || only.AvgDaysToWin != nil {
		t.Fatalf("all lost: rate 0 and no days to win, got %v %v", only.WinRate90d, only.AvgDaysToWin)
	}
}

func TestBuildReportPipelinesKeepOrderAndEveryStage(t *testing.T) {
	deals := []PDDeal{
		{ID: 1, Status: "open", Value: 100, PipelineID: 1, StageID: 12},
		{ID: 2, Status: "open", Value: 300, PipelineID: 1, StageID: 12, Probability: prob(100)},
		{ID: 3, Status: "won", Value: 999, PipelineID: 1, StageID: 12},
	}
	r := build(deals)
	if len(r.Pipelines) != 2 || r.Pipelines[0].Name != "Partners" || r.Pipelines[1].Name != "Direct" {
		t.Fatalf("pipelines must keep the given order: %+v", r.Pipelines)
	}
	partners := r.Pipelines[0]
	if len(partners.Stages) != 1 || partners.Stages[0].Count != 0 || partners.OpenCount != 0 {
		t.Fatalf("an empty stage is still listed: %+v", partners)
	}
	direct := r.Pipelines[1]
	if direct.Stages[0].Name != "Qualified" || direct.Stages[1].Name != "Proposal" {
		t.Fatalf("stages sorted by order: %+v", direct.Stages)
	}
	want := ReportStage{ID: 12, Name: "Proposal", Probability: 50, Count: 2, Value: 400, Weighted: 350}
	if direct.Stages[1] != want || direct.OpenValue != 400 || direct.OpenCount != 2 {
		t.Fatalf("open deals only: %+v", direct)
	}
}

func TestBuildReportWeeksStartMonday(t *testing.T) {
	deals := []PDDeal{
		// Monday 00:00 of the current week (now is Sunday the 29th).
		{ID: 1, Status: "open", Value: 1, AddTime: "2026-11-23 00:00:00"},
		// Sunday 23:59 the week before.
		{ID: 2, Status: "open", Value: 2, AddTime: "2026-11-22 23:59:59"},
		// The oldest week shown starts on 2026-09-07.
		{ID: 3, Status: "open", Value: 4, AddTime: "2026-09-07 00:00:00"},
		{ID: 4, Status: "open", Value: 8, AddTime: "2026-09-06 23:59:59"},
	}
	w := build(deals).Weekly
	if w[0].WeekStart != "2026-09-07" || w[11].WeekStart != "2026-11-23" {
		t.Fatalf("weeks from %s to %s, want 2026-09-07 to 2026-11-23", w[0].WeekStart, w[11].WeekStart)
	}
	if w[11].Value != 1 || w[10].Value != 2 || w[0].Value != 4 {
		t.Fatalf("deals in the wrong weeks: %+v", w)
	}
}

func TestBuildReportMonths(t *testing.T) {
	deals := []PDDeal{
		{ID: 1, Status: "won", Value: 10, AddTime: "2026-01-01 00:00:00", WonTime: "2026-11-01 00:00:00"},
		{ID: 2, Status: "lost", Value: 5, AddTime: "2026-01-01 00:00:00", LostTime: "2026-06-30 23:59:59"},
		{ID: 3, Status: "lost", Value: 7, AddTime: "2026-01-01 00:00:00", LostTime: "2026-05-31 23:59:59"}, // before the window
	}
	m := build(deals).Monthly
	if m[0].Month != "2026-06" || m[5].Month != "2026-11" {
		t.Fatalf("months %s..%s, want 2026-06..2026-11", m[0].Month, m[5].Month)
	}
	if m[5].WonCount != 1 || m[5].WonValue != 10 || m[0].LostCount != 1 || m[0].LostValue != 5 {
		t.Fatalf("won by won time, lost by lost time: %+v", m)
	}
}

func TestBuildReportForecastBuckets(t *testing.T) {
	deals := []PDDeal{
		{ID: 1, Status: "open", Value: 1, StageID: 11, ExpectedCloseDate: "2026-11-28"}, // yesterday: overdue
		{ID: 2, Status: "open", Value: 2, StageID: 11, ExpectedCloseDate: "2026-11-29"}, // today: not overdue
		{ID: 3, Status: "open", Value: 4, StageID: 11, ExpectedCloseDate: "2027-04-30"}, // the sixth month
		{ID: 4, Status: "open", Value: 8, StageID: 11, ExpectedCloseDate: "2027-05-01"}, // later
		{ID: 5, Status: "open", Value: 16, StageID: 11},                                 // undated
		{ID: 6, Status: "won", Value: 32, ExpectedCloseDate: "2026-12-01"},              // not open
	}
	f := build(deals).Forecast
	var order []string
	got := map[string]ReportForecast{}
	for _, b := range f {
		order = append(order, b.Bucket)
		got[b.Bucket] = b
	}
	want := []string{"overdue", "2026-11", "2026-12", "2027-01", "2027-02", "2027-03", "2027-04", "later", "undated"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("bucket order %v, want %v", order, want)
	}
	for b, v := range map[string]float64{"overdue": 1, "2026-11": 2, "2027-04": 4, "later": 8, "undated": 16, "2026-12": 0} {
		if got[b].Value != v {
			t.Errorf("%s value = %v, want %v", b, got[b].Value, v)
		}
	}
	if got["undated"].Weighted != 1.6 || got["undated"].Count != 1 {
		t.Errorf("undated weighted = %+v", got["undated"])
	}
}

func TestBuildReportLists(t *testing.T) {
	deals := []PDDeal{
		{ID: 1, Title: "Moved lately", Status: "open", Value: 1, PipelineID: 1, StageID: 12, OrgName: "Acme",
			AddTime: pdt(ago(50)), StageChangeTime: pdt(ago(1))},
		{ID: 2, Title: "Moved earlier", Status: "open", Value: 1, PipelineID: 1, StageID: 11,
			AddTime: pdt(ago(50)), StageChangeTime: pdt(ago(7))},
		{ID: 3, Title: "Moved too long ago", Status: "open", Value: 1, PipelineID: 1, StageID: 11,
			AddTime: pdt(ago(50)), StageChangeTime: pdt(ago(8))},
		{ID: 4, Title: "Won, moved", Status: "won", Value: 1, StageChangeTime: pdt(ago(1)), WonTime: pdt(ago(1))},
		{ID: 5, Title: "Lost old", Status: "lost", Value: 1, LostTime: pdt(ago(20)), LostReason: "price"},
		{ID: 6, Title: "Lost new", Status: "lost", Value: 1, LostTime: pdt(ago(2)), LostReason: "timing"},
		{ID: 7, Title: "Lost long ago", Status: "lost", Value: 1, LostTime: pdt(ago(40))},
		{ID: 8, Title: "Late", Status: "open", Value: 3, ExpectedCloseDate: "2026-11-01"},
		{ID: 9, Title: "Later", Status: "open", Value: 5, ExpectedCloseDate: "2026-10-01", Currency: "EUR"},
	}
	r := BuildReport(rpPipelines, rpStages, deals, reportSettings(), reportNow,
		map[int64]string{6: "c6", 8: "c8", 99: "gone"},
		func(id int64) string { return fmt.Sprintf("https://x.pipedrive.com/deal/%d", id) })

	ids := func(ds []ReportDeal) []int64 {
		out := []int64{}
		for _, d := range ds {
			out = append(out, d.ID)
		}
		return out
	}
	if got := ids(r.Moved); !reflect.DeepEqual(got, []int64{1, 2}) {
		t.Errorf("moved = %v, want open deals within 7 days, newest first [1 2]", got)
	}
	m := r.Moved[0]
	if m.Pipeline != "Direct" || m.Stage != "Proposal" || m.Org != "Acme" || m.Status != "open" ||
		m.At != pdt(ago(1)) || m.URL != "https://x.pipedrive.com/deal/1" {
		t.Errorf("moved deal fields: %+v", m)
	}
	if got := ids(r.LostRecent); !reflect.DeepEqual(got, []int64{6, 5}) {
		t.Errorf("lost recent = %v, want [6 5]", got)
	}
	if r.LostRecent[0].LostReason != "timing" {
		t.Errorf("lost reason: %+v", r.LostRecent[0])
	}
	if got := ids(r.Overdue); !reflect.DeepEqual(got, []int64{9, 8}) {
		t.Errorf("overdue = %v, want oldest expected date first [9 8]", got)
	}
	if r.Overdue[0].At != "2026-10-01" || r.Overdue[0].Value != 10 {
		t.Errorf("overdue deal: %+v", r.Overdue[0])
	}
	if r.Totals.OverdueCount != 2 || r.Totals.OverdueValue != 13 {
		t.Errorf("overdue totals: %+v", r.Totals)
	}
	if got := ids(r.FromSales); !reflect.DeepEqual(got, []int64{6, 8}) {
		t.Errorf("from sales = %v, want any status [6 8]", got)
	}
	if r.FromSales[0].CompanyID != "c6" || r.FromSales[0].Status != "lost" {
		t.Errorf("from sales deal: %+v", r.FromSales[0])
	}
}
