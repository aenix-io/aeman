package sales

import (
	"math"
	"sort"
	"time"
)

// Pipedrive's wire formats: moments are "YYYY-MM-DD HH:MM:SS" in UTC, the
// expected close date a plain day.
const (
	pdTimeLayout = "2006-01-02 15:04:05"
	pdDayLayout  = "2006-01-02"
)

// The windows of the report. A window "within the last N days" includes its
// boundary moment: a deal added exactly 30 days ago is new, not previous.
const (
	reportWindow   = 30 * 24 * time.Hour
	winRateWindow  = 90 * 24 * time.Hour
	daysToWinSpan  = 180 * 24 * time.Hour
	movedWindow    = 7 * 24 * time.Hour
	reportWeeks    = 12
	reportMonths   = 6
	forecastMonths = 6
)

// parsePDTime reads a Pipedrive moment; ok is false when it is unset or
// unreadable, and such a deal simply stays out of the windows that need it.
func parsePDTime(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation(pdTimeLayout, s, time.UTC)
	if err != nil {
		// The v2 API and hand-made fixtures send RFC 3339; accept it too.
		if t, err = time.Parse(time.RFC3339, s); err != nil {
			return time.Time{}, false
		}
	}
	return t.UTC(), true
}

// parsePDDay reads an expected close date as midnight UTC of that day.
func parsePDDay(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation(pdDayLayout, s, time.UTC)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// within reports whether t is set and lies in [from, to).
func within(t time.Time, ok bool, from, to time.Time) bool {
	return ok && !t.Before(from) && t.Before(to)
}

// dayStart is midnight UTC of t's day.
func dayStart(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// weekStart is the Monday that begins t's week.
func weekStart(t time.Time) time.Time {
	d := dayStart(t)
	// Weekday counts from Sunday; shift so Monday is 0 and Sunday 6.
	back := (int(d.Weekday()) + 6) % 7
	return d.AddDate(0, 0, -back)
}

// monthStart is the first day of t's month.
func monthStart(t time.Time) time.Time {
	y, m, _ := t.UTC().Date()
	return time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
}

// reportDeal is a deal with what every rule reads already resolved: its
// value in the report currency, its probability and its parsed moments.
type reportDeal struct {
	d                      PDDeal
	value, p               float64
	add, change, won, lost time.Time
	addOK, changeOK        bool
	wonOK, lostOK          bool
	expected               time.Time
	expectedOK             bool
}

func (r reportDeal) weighted() float64 { return r.value * r.p / 100 }

// reportBuilder holds what every section of the report reads: the resolved
// deals, the lookups and the moments the windows are cut at.
type reportBuilder struct {
	pipelines    []PDPipeline
	stages       []PDStage
	stageByID    map[int64]PDStage
	pipelineName map[int64]string
	deals        []reportDeal
	unknown      map[string]bool
	fromSales    map[int64]string
	dealURL      func(id int64) string
	now, today   time.Time
	cut30, cut60 time.Time
	// end closes every "within the last N days" window: a second past now
	// keeps a deal stamped this very moment inside.
	end time.Time
}

// BuildReport derives the pipeline tab from Pipedrive's pipelines, stages and
// deals as of now. fromSales maps a deal id to the sales company it was pushed
// from; dealURL, when given, links each listed deal back to Pipedrive. Every
// value is converted to st.Currency; deleted deals do not exist for it.
func BuildReport(pipelines []PDPipeline, stages []PDStage, deals []PDDeal, st Settings, now time.Time, fromSales map[int64]string, dealURL func(id int64) string) Report {
	now = now.UTC()
	b := &reportBuilder{
		pipelines:    pipelines,
		stages:       stages,
		stageByID:    make(map[int64]PDStage, len(stages)),
		pipelineName: make(map[int64]string, len(pipelines)),
		unknown:      map[string]bool{},
		fromSales:    fromSales,
		dealURL:      dealURL,
		now:          now,
		today:        dayStart(now),
		cut30:        now.Add(-reportWindow),
		cut60:        now.Add(-2 * reportWindow),
		end:          now.Add(time.Second),
	}
	for _, s := range stages {
		b.stageByID[s.ID] = s
	}
	for _, p := range pipelines {
		b.pipelineName[p.ID] = p.Name
	}
	b.resolve(deals, st)

	rep := Report{
		GeneratedAt: now.Format(time.RFC3339),
		Currency:    st.Currency,
		Moved:       []ReportDeal{},
		LostRecent:  []ReportDeal{},
		Overdue:     []ReportDeal{},
		FromSales:   []ReportDeal{},
	}
	b.totalsAndLists(&rep)
	rep.Pipelines = b.pipelineStages()
	rep.Weekly = b.weekly()
	rep.Monthly = b.monthly()
	rep.Forecast = b.forecast()
	if len(b.unknown) > 0 {
		for c := range b.unknown {
			rep.UnknownCurrencies = append(rep.UnknownCurrencies, c)
		}
		sort.Strings(rep.UnknownCurrencies)
	}
	return rep
}

// resolve drops the deleted deals and resolves the rest: value in the report
// currency, probability, parsed moments.
func (b *reportBuilder) resolve(deals []PDDeal, st Settings) {
	for _, d := range deals {
		if d.Status == "deleted" {
			continue
		}
		rd := reportDeal{d: d, value: d.Value}
		if d.Currency != "" && d.Currency != st.Currency {
			if rate, ok := st.FX[d.Currency]; ok {
				rd.value = d.Value * rate
			} else {
				// At par rather than dropped: a missing rate should skew the
				// numbers visibly, not hide the deal; the report flags it.
				b.unknown[d.Currency] = true
			}
		}
		if d.Probability != nil {
			rd.p = *d.Probability
		} else {
			rd.p = b.stageByID[d.StageID].Probability
		}
		rd.add, rd.addOK = parsePDTime(d.AddTime)
		rd.change, rd.changeOK = parsePDTime(d.StageChangeTime)
		rd.won, rd.wonOK = parsePDTime(d.WonTime)
		rd.lost, rd.lostOK = parsePDTime(d.LostTime)
		rd.expected, rd.expectedOK = parsePDDay(d.ExpectedCloseDate)
		b.deals = append(b.deals, rd)
	}
}

// listed is a deal as a list shows it, At naming the moment the list is about.
func (b *reportBuilder) listed(rd reportDeal, at string) ReportDeal {
	out := ReportDeal{
		ID: rd.d.ID, Title: rd.d.Title, Org: rd.d.OrgName,
		Pipeline: b.pipelineName[rd.d.PipelineID], Stage: b.stageByID[rd.d.StageID].Name,
		Status: rd.d.Status, Value: rd.value, At: at,
	}
	if b.dealURL != nil {
		out.URL = b.dealURL(rd.d.ID)
	}
	return out
}

// totalsAndLists fills the headline numbers and the deal lists.
func (b *reportBuilder) totalsAndLists(rep *Report) {
	t := &rep.Totals
	var won90, lost90, wins int
	var winDays float64
	for _, rd := range b.deals {
		open := rd.d.Status == "open"
		isWon := rd.d.Status == "won"
		isLost := rd.d.Status == "lost"
		if open {
			t.OpenValue += rd.value
			t.OpenCount++
			t.WeightedValue += rd.weighted()
		}
		if b.openAtCut(rd) {
			t.OpenValue30dAgo += rd.value
		}
		if within(rd.add, rd.addOK, b.cut30, b.end) {
			t.New30dValue += rd.value
			t.New30dCount++
		} else if within(rd.add, rd.addOK, b.cut60, b.cut30) {
			t.NewPrev30dValue += rd.value
			t.NewPrev30dCount++
		}
		if isWon && within(rd.won, rd.wonOK, b.cut30, b.end) {
			t.Won30dValue += rd.value
			t.Won30dCount++
		}
		if isLost && within(rd.lost, rd.lostOK, b.cut30, b.end) {
			t.Lost30dValue += rd.value
			t.Lost30dCount++
			ld := b.listed(rd, rd.d.LostTime)
			ld.LostReason = rd.d.LostReason
			rep.LostRecent = append(rep.LostRecent, ld)
		}
		if isWon && within(rd.won, rd.wonOK, b.now.Add(-winRateWindow), b.end) {
			won90++
		}
		if isLost && within(rd.lost, rd.lostOK, b.now.Add(-winRateWindow), b.end) {
			lost90++
		}
		if isWon && rd.addOK && within(rd.won, rd.wonOK, b.now.Add(-daysToWinSpan), b.end) {
			winDays += rd.won.Sub(rd.add).Hours() / 24
			wins++
		}
		if open && rd.expectedOK && rd.expected.Before(b.today) {
			t.OverdueCount++
			t.OverdueValue += rd.value
			rep.Overdue = append(rep.Overdue, b.listed(rd, rd.d.ExpectedCloseDate))
		}
		if open && within(rd.change, rd.changeOK, b.now.Add(-movedWindow), b.end) {
			rep.Moved = append(rep.Moved, b.listed(rd, rd.d.StageChangeTime))
		}
		if company, ok := b.fromSales[rd.d.ID]; ok {
			fd := b.listed(rd, rd.d.AddTime)
			fd.CompanyID = company
			rep.FromSales = append(rep.FromSales, fd)
		}
	}
	if won90+lost90 > 0 {
		r := float64(won90) / float64(won90+lost90)
		t.WinRate90d = &r
	}
	if wins > 0 {
		avg := math.Round(winDays/float64(wins)*10) / 10
		t.AvgDaysToWin = &avg
	}
	// The At strings sort as the moments they name: both layouts are
	// zero-padded and big-endian.
	sort.SliceStable(rep.Moved, func(i, j int) bool { return rep.Moved[i].At > rep.Moved[j].At })
	sort.SliceStable(rep.LostRecent, func(i, j int) bool { return rep.LostRecent[i].At > rep.LostRecent[j].At })
	sort.SliceStable(rep.Overdue, func(i, j int) bool { return rep.Overdue[i].At < rep.Overdue[j].At })
	sort.SliceStable(rep.FromSales, func(i, j int) bool { return rep.FromSales[i].At > rep.FromSales[j].At })
}

// openAtCut reports whether a deal was open thirty days ago: it existed
// before the cut and had not closed before it; a deal closed at or after the
// cut was still open then.
func (b *reportBuilder) openAtCut(rd reportDeal) bool {
	if !rd.addOK || !rd.add.Before(b.cut30) {
		return false
	}
	switch rd.d.Status {
	case "open":
		return true
	case "won":
		return rd.wonOK && !rd.won.Before(b.cut30)
	case "lost":
		return rd.lostOK && !rd.lost.Before(b.cut30)
	}
	return false
}

// pipelineStages is every pipeline in the given order with every stage
// shown, even empty, so the funnel keeps its shape.
func (b *reportBuilder) pipelineStages() []ReportPipeline {
	out := []ReportPipeline{}
	for _, p := range b.pipelines {
		rp := ReportPipeline{ID: p.ID, Name: p.Name, Stages: []ReportStage{}}
		var ps []PDStage
		for _, s := range b.stages {
			if s.PipelineID == p.ID {
				ps = append(ps, s)
			}
		}
		sort.SliceStable(ps, func(i, j int) bool { return ps[i].Order < ps[j].Order })
		at := make(map[int64]int, len(ps))
		for i, s := range ps {
			at[s.ID] = i
			rp.Stages = append(rp.Stages, ReportStage{ID: s.ID, Name: s.Name, Probability: s.Probability})
		}
		for _, rd := range b.deals {
			if rd.d.Status != "open" || rd.d.PipelineID != p.ID {
				continue
			}
			rp.OpenValue += rd.value
			rp.OpenCount++
			if i, ok := at[rd.d.StageID]; ok {
				rs := &rp.Stages[i]
				rs.Count++
				rs.Value += rd.value
				rs.Weighted += rd.weighted()
			}
		}
		out = append(out, rp)
	}
	return out
}

// weekly is the new pipeline per week, oldest first, the current week last.
func (b *reportBuilder) weekly() []ReportWeek {
	firstWeek := weekStart(b.now).AddDate(0, 0, -7*(reportWeeks-1))
	out := make([]ReportWeek, reportWeeks)
	for i := range out {
		out[i].WeekStart = firstWeek.AddDate(0, 0, 7*i).Format(pdDayLayout)
	}
	for _, rd := range b.deals {
		if !rd.addOK || rd.add.Before(firstWeek) || !rd.add.Before(b.end) {
			continue
		}
		if i := int(weekStart(rd.add).Sub(firstWeek).Hours() / (24 * 7)); i >= 0 && i < reportWeeks {
			out[i].Count++
			out[i].Value += rd.value
		}
	}
	return out
}

// monthly is what was won and lost per month, oldest first, the current
// month last.
func (b *reportBuilder) monthly() []ReportMonth {
	firstMonth := monthStart(b.now).AddDate(0, -(reportMonths - 1), 0)
	out := make([]ReportMonth, reportMonths)
	monthAt := make(map[string]int, reportMonths)
	for i := range out {
		k := firstMonth.AddDate(0, i, 0).Format("2006-01")
		out[i].Month = k
		monthAt[k] = i
	}
	for _, rd := range b.deals {
		if rd.d.Status == "won" && rd.wonOK {
			if i, ok := monthAt[rd.won.Format("2006-01")]; ok {
				out[i].WonCount++
				out[i].WonValue += rd.value
			}
		}
		if rd.d.Status == "lost" && rd.lostOK {
			if i, ok := monthAt[rd.lost.Format("2006-01")]; ok {
				out[i].LostCount++
				out[i].LostValue += rd.value
			}
		}
	}
	return out
}

// forecast is the open pipeline by expected close: overdue, this month and
// the next five, later, undated.
func (b *reportBuilder) forecast() []ReportForecast {
	out := []ReportForecast{{Bucket: "overdue"}}
	forecastAt := map[string]int{}
	for i := 0; i < forecastMonths; i++ {
		k := monthStart(b.now).AddDate(0, i, 0).Format("2006-01")
		forecastAt[k] = len(out)
		out = append(out, ReportForecast{Bucket: k})
	}
	later := len(out)
	out = append(out, ReportForecast{Bucket: "later"}, ReportForecast{Bucket: "undated"})
	for _, rd := range b.deals {
		if rd.d.Status != "open" {
			continue
		}
		var i int
		switch {
		case !rd.expectedOK:
			i = later + 1
		case rd.expected.Before(b.today):
			i = 0
		default:
			var ok bool
			if i, ok = forecastAt[rd.expected.Format("2006-01")]; !ok {
				// Not overdue and not within the six months: past them.
				i = later
			}
		}
		f := &out[i]
		f.Count++
		f.Value += rd.value
		f.Weighted += rd.weighted()
	}
	return out
}
