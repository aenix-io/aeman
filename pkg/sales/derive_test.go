package sales

import (
	"fmt"
	"reflect"
	"testing"
)

const day = "2026-12-01" // a Tuesday

func touch(id, person, company, kind, at string) Touch {
	return Touch{ID: id, PersonID: person, CompanyID: company, Kind: TouchKind(kind), At: at, By: "tim"}
}

func person(id, company string) Person { return Person{ID: id, Name: id, CompanyID: company} }

func company(id string) Company { return Company{ID: id, Name: id, Segment: SegmentDream100} }

func findPerson(t *testing.T, v View, id string) PersonView {
	t.Helper()
	for _, p := range v.People {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("no person %s", id)
	return PersonView{}
}

func findCompany(t *testing.T, v View, id string) CompanyView {
	t.Helper()
	for _, c := range v.Companies {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("no company %s", id)
	return CompanyView{}
}

func TestPersonStage(t *testing.T) {
	cases := []struct {
		name    string
		touches []Touch
		want    PersonStage
	}{
		{"never touched is cold", nil, StageCold},
		{"one comment is warming", []Touch{touch("1", "p", "c", "comment_post", "2026-11-20")}, StageWarming},
		{"their reaction alone warms too", []Touch{touch("1", "p", "c", "reacted", "2026-11-20")}, StageWarming},
		{"three touches without a reaction stay warming", []Touch{
			touch("1", "p", "c", "comment_post", "2026-11-10"),
			touch("2", "p", "c", "same_thread", "2026-11-15"),
			touch("3", "p", "c", "like", "2026-11-20"),
		}, StageWarming},
		{"three touches and one reaction is ready", []Touch{
			touch("1", "p", "c", "comment_post", "2026-11-10"),
			touch("2", "p", "c", "same_thread", "2026-11-15"),
			touch("3", "p", "c", "like", "2026-11-20"),
			touch("4", "p", "c", "reacted", "2026-11-21"),
		}, StageReady},
		{"meeting in person counts on both sides", []Touch{
			touch("1", "p", "c", "met", "2026-11-10"),
			touch("2", "p", "c", "comment_post", "2026-11-15"),
			touch("3", "p", "c", "comment_post", "2026-11-20"),
		}, StageReady},
		{"a request sent before readiness still invites", []Touch{touch("1", "p", "c", "connect_sent", "2026-11-20")}, StageInvited},
		{"accepted is connected", []Touch{
			touch("1", "p", "c", "connect_sent", "2026-11-20"),
			touch("2", "p", "c", "connect_accepted", "2026-11-21"),
		}, StageConnected},
		{"a like after connecting never goes back", []Touch{
			touch("1", "p", "c", "connect_accepted", "2026-11-21"),
			touch("2", "p", "c", "like", "2026-11-25"),
		}, StageConnected},
		{"a plain message moves nothing", []Touch{
			touch("1", "p", "c", "connect_accepted", "2026-11-21"),
			touch("2", "p", "c", "message", "2026-11-25"),
		}, StageConnected},
		{"an offer pitches", []Touch{touch("1", "p", "c", "offer", "2026-11-25")}, StagePitched},
		{"an answer is replied", []Touch{touch("1", "p", "c", "offer", "2026-11-25"), touch("2", "p", "c", "replied", "2026-11-26")}, StageReplied},
		{"a meeting is commercial", []Touch{touch("1", "p", "c", "meeting", "2026-11-26")}, StageCommercial},
		{"asking for pricing is commercial", []Touch{touch("1", "p", "c", "commercial_reply", "2026-11-26")}, StageCommercial},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := Derive(Dataset{Settings: DefaultSettings(), Companies: []Company{company("c")}, People: []Person{person("p", "c")}, Touches: tc.touches}, day)
			if got := findPerson(t, v, "p").Stage; got != tc.want {
				t.Fatalf("stage = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestReadinessThresholdsComeFromSettings(t *testing.T) {
	st := DefaultSettings()
	st.ConnectAfterTouches = 1
	st.ConnectAfterReactions = 0
	v := Derive(Dataset{Settings: st, People: []Person{person("p", "")}, Touches: []Touch{touch("1", "p", "", "comment_post", "2026-11-30")}}, day)
	p := findPerson(t, v, "p")
	if p.Stage != StageReady || !p.ReadyToConnect {
		t.Fatalf("one touch, zero reactions needed: stage %s ready %v", p.Stage, p.ReadyToConnect)
	}
	if !reflect.DeepEqual(v.Today.Ready, []string{"p"}) {
		t.Fatalf("ready list = %v", v.Today.Ready)
	}
}

func TestQuietDays(t *testing.T) {
	cases := []struct {
		name      string
		last      string
		wantDays  int
		wantQuiet bool
	}{
		{"touched today", "2026-12-01", 0, false},
		{"thirteen days is not yet quiet", "2026-11-18", 13, false},
		{"fourteen days is quiet", "2026-11-17", 14, true},
		{"a reaction of theirs resets the clock too", "2026-11-30", 1, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := Derive(Dataset{Settings: DefaultSettings(), People: []Person{person("p", "")},
				Touches: []Touch{touch("0", "p", "", "comment_post", "2026-10-01"), touch("1", "p", "", "reacted", tc.last)}}, day)
			p := findPerson(t, v, "p")
			if p.QuietDays == nil || *p.QuietDays != tc.wantDays || p.Quiet != tc.wantQuiet {
				t.Fatalf("quiet days %v quiet %v, want %d %v", p.QuietDays, p.Quiet, tc.wantDays, tc.wantQuiet)
			}
		})
	}
	t.Run("never touched has no quiet days and is not quiet", func(t *testing.T) {
		v := Derive(Dataset{Settings: DefaultSettings(), People: []Person{person("p", "")}}, day)
		p := findPerson(t, v, "p")
		if p.QuietDays != nil || p.Quiet || len(v.Today.Quiet) != 0 {
			t.Fatalf("got %v %v %v", p.QuietDays, p.Quiet, v.Today.Quiet)
		}
	})
	t.Run("a parked company's people are never quiet", func(t *testing.T) {
		c := company("c")
		c.Parked = true
		v := Derive(Dataset{Settings: DefaultSettings(), Companies: []Company{c}, People: []Person{person("p", "c")},
			Touches: []Touch{touch("1", "p", "c", "comment_post", "2026-10-01")}}, day)
		if findPerson(t, v, "p").Quiet || len(v.Today.Quiet) != 0 {
			t.Fatal("parked company's person listed as quiet")
		}
	})
	t.Run("the quiet list is quietest first", func(t *testing.T) {
		v := Derive(Dataset{Settings: DefaultSettings(), People: []Person{person("a", ""), person("b", "")},
			Touches: []Touch{touch("1", "a", "", "comment_post", "2026-11-10"), touch("2", "b", "", "comment_post", "2026-10-10")}}, day)
		if !reflect.DeepEqual(v.Today.Quiet, []string{"b", "a"}) {
			t.Fatalf("quiet = %v", v.Today.Quiet)
		}
	})
}

func TestLastTouchIsTheNewestOfTheDayByLoggingOrder(t *testing.T) {
	v := Derive(Dataset{Settings: DefaultSettings(), People: []Person{person("p", "")},
		Touches: []Touch{
			touch("02", "p", "", "reacted", "2026-11-30"),
			touch("01", "p", "", "comment_post", "2026-11-30"),
			touch("00", "p", "", "like", "2026-11-01"),
		}}, day)
	lt := findPerson(t, v, "p").LastTouch
	if lt == nil || lt.Kind != TouchReacted || lt.At != "2026-11-30" {
		t.Fatalf("last touch = %+v", lt)
	}
}

func connected(p, c string) []Touch {
	return []Touch{touch(p+"-1", p, c, "connect_sent", "2026-11-01"), touch(p+"-2", p, c, "connect_accepted", "2026-11-02")}
}

func TestOfferReasons(t *testing.T) {
	sig := func(id, company, personID string, rel int, at string) Signal {
		return Signal{ID: id, CompanyID: company, PersonID: personID, Relevance: rel, At: at, Category: SignalNews, Title: "t" + id}
	}
	cases := []struct {
		name    string
		touches []Touch
		signals []Signal
		events  []Event
		want    int
	}{
		{"connected with nothing new has no reason", nil, nil, nil, 0},
		{"their own post in the window is a reason", nil, []Signal{sig("1", "c", "p", 1, "2026-11-25")}, nil, 1},
		{"company news of relevance 2 is a reason", nil, []Signal{sig("1", "c", "", 2, "2026-11-25")}, nil, 1},
		{"company news of relevance 1 is not", nil, []Signal{sig("1", "c", "", 1, "2026-11-25")}, nil, 0},
		{"another company's news is not", nil, []Signal{sig("1", "x", "", 3, "2026-11-25")}, nil, 0},
		{"a signal older than the window is not", nil, []Signal{sig("1", "c", "p", 3, "2026-11-16")}, nil, 0},
		{"the window's first day still counts", nil, []Signal{sig("1", "c", "p", 3, "2026-11-17")}, nil, 1},
		{"a signal already answered by an offer is not", []Touch{touch("o", "p", "c", "offer", "2026-11-26")}, []Signal{sig("1", "c", "p", 3, "2026-11-25")}, nil, 0},
		{"an offer on the signal's own day answers it", []Touch{touch("o", "p", "c", "message", "2026-11-25")}, []Signal{sig("1", "c", "p", 3, "2026-11-25")}, nil, 0},
		{"an upcoming event is a reason", nil, nil, []Event{{ID: "e", Name: "AenixCon", Date: "2026-12-15", CreatedAt: "2026-11-20T10:00:00Z"}}, 1},
		{"an event beyond the lookahead is not", nil, nil, []Event{{ID: "e", Name: "Later", Date: "2027-01-15"}}, 0},
		{"a past event is not", nil, nil, []Event{{ID: "e", Name: "Past", Date: "2026-11-30"}}, 0},
		{"an event already written about is not", []Touch{touch("o", "p", "c", "offer", "2026-11-28")}, nil,
			[]Event{{ID: "e", Name: "AenixCon", Date: "2026-12-15", CreatedAt: "2026-11-20T10:00:00Z"}}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := Derive(Dataset{Settings: DefaultSettings(), Companies: []Company{company("c")}, People: []Person{person("p", "c")},
				Touches: append(connected("p", "c"), tc.touches...), Signals: tc.signals, Events: tc.events}, day)
			p := findPerson(t, v, "p")
			if len(p.OfferReasons) != tc.want {
				t.Fatalf("reasons = %v, want %d", p.OfferReasons, tc.want)
			}
			if (len(v.Today.Offers) > 0) != (tc.want > 0) {
				t.Fatalf("today's offers = %v", v.Today.Offers)
			}
		})
	}
	t.Run("only connected, pitched or replied people get reasons", func(t *testing.T) {
		for _, kinds := range [][]string{{"comment_post"}, {"connect_sent"}, {"meeting"}} {
			var ts []Touch
			for i, k := range kinds {
				ts = append(ts, touch(fmt.Sprint(i), "p", "c", k, "2026-11-01"))
			}
			v := Derive(Dataset{Settings: DefaultSettings(), Companies: []Company{company("c")}, People: []Person{person("p", "c")},
				Touches: ts, Signals: []Signal{sig("1", "c", "p", 3, "2026-11-25")}}, day)
			if r := findPerson(t, v, "p").OfferReasons; len(r) != 0 {
				t.Fatalf("%v: reasons %v", kinds, r)
			}
		}
	})
}

func TestCompanyStage(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*Company)
		touches []Touch
		want    CompanyStage
	}{
		{"nothing happened is research", nil, nil, CompanyResearch},
		{"a comment on the company page warms it", nil, []Touch{touch("1", "", "c", "comment_company_post", "2026-11-20")}, CompanyWarming},
		{"a ready person keeps it warming", nil, []Touch{touch("1", "a", "c", "met", "2026-11-20"), touch("2", "a", "c", "like", "2026-11-21"), touch("3", "a", "c", "like", "2026-11-22")}, CompanyWarming},
		{"an invited person makes it connected", nil, []Touch{touch("1", "a", "c", "connect_sent", "2026-11-20")}, CompanyConnected},
		{"a reply makes it a conversation", nil, []Touch{touch("1", "a", "c", "replied", "2026-11-20")}, CompanyConversation},
		{"the furthest person decides", nil, []Touch{touch("1", "a", "c", "like", "2026-11-20"), touch("2", "b", "c", "meeting", "2026-11-20")}, CompanyCommercial},
		{"pushed is pipedrive", func(c *Company) { c.Pipedrive = &PipedriveLink{DealID: 1} }, []Touch{touch("1", "a", "c", "meeting", "2026-11-20")}, CompanyPipedrive},
		{"parked wins over everything", func(c *Company) { c.Parked = true; c.Pipedrive = &PipedriveLink{DealID: 1} }, nil, CompanyParked},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := company("c")
			if tc.mutate != nil {
				tc.mutate(&c)
			}
			v := Derive(Dataset{Settings: DefaultSettings(), Companies: []Company{c}, People: []Person{person("a", "c"), person("b", "c")}, Touches: tc.touches}, day)
			if got := findCompany(t, v, "c").Stage; got != tc.want {
				t.Fatalf("stage = %s, want %s", got, tc.want)
			}
		})
	}
	t.Run("a person who left no longer counts for the company", func(t *testing.T) {
		gone := person("a", "")
		gone.Alumni = true
		v := Derive(Dataset{Settings: DefaultSettings(), Companies: []Company{company("c")}, People: []Person{gone},
			Touches: []Touch{touch("1", "a", "c", "meeting", "2026-11-20")}}, day)
		cv := findCompany(t, v, "c")
		if cv.PeopleCount != 0 || cv.CanPush {
			t.Fatalf("alumni counted: people %d can push %v", cv.PeopleCount, cv.CanPush)
		}
		if cv.LastTouch == nil || cv.LastTouch.At != "2026-11-20" {
			t.Fatalf("the company's history keeps the touch: %+v", cv.LastTouch)
		}
	})
}

func TestCanPush(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*Company)
		touches []Touch
		want    bool
	}{
		{"no commercial answer blocks", nil, []Touch{touch("1", "a", "c", "replied", "2026-11-20")}, false},
		{"a booked meeting opens it", nil, []Touch{touch("1", "a", "c", "meeting", "2026-11-20")}, true},
		{"a foundation is never pushed", func(c *Company) { c.Segment = SegmentFoundation }, []Touch{touch("1", "a", "c", "meeting", "2026-11-20")}, false},
		{"a pushed company is not pushed twice", func(c *Company) { c.Pipedrive = &PipedriveLink{DealID: 7} }, []Touch{touch("1", "a", "c", "meeting", "2026-11-20")}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := company("c")
			if tc.mutate != nil {
				tc.mutate(&c)
			}
			v := Derive(Dataset{Settings: DefaultSettings(), Companies: []Company{c}, People: []Person{person("a", "c")}, Touches: tc.touches}, day)
			_, ok, why := v.CanPush("c")
			if ok != tc.want {
				t.Fatalf("can push = %v (%s), want %v", ok, why, tc.want)
			}
			if !ok && why == "" {
				t.Fatal("a refusal must say why")
			}
		})
	}
}

func TestBatch(t *testing.T) {
	t.Run("automatic size is a fifth of the active companies within 20..30", func(t *testing.T) {
		for _, tc := range []struct{ active, want int }{{0, 20}, {48, 20}, {100, 20}, {101, 21}, {150, 30}, {400, 30}} {
			if got := BatchSize(DefaultSettings(), tc.active); got != tc.want {
				t.Errorf("BatchSize(%d) = %d, want %d", tc.active, got, tc.want)
			}
		}
		st := DefaultSettings()
		st.BatchSize = 7
		if got := BatchSize(st, 400); got != 7 {
			t.Errorf("explicit size = %d", got)
		}
	})
	mk := func(id, researched, people string) Company {
		c := company(id)
		c.ResearchedAt, c.PeopleCheckedAt = researched, people
		return c
	}
	st := DefaultSettings()
	st.BatchSize = 3
	v := Derive(Dataset{Settings: st, Companies: []Company{
		mk("fresh", "2026-11-30", "2026-11-30"),      // passed yesterday: not due
		mk("week-old", "2026-11-24", "2026-11-24"),   // exactly seven days: due
		mk("six-days", "2026-11-25", "2026-11-25"),   // not due
		mk("never", "", ""),                          // due, first
		mk("half", "2026-11-30", ""),                 // people never checked: due
		mk("done-today", "2026-12-01", "2026-11-01"), // passed today: in the batch first
		func() Company { c := mk("parked", "", ""); c.Parked = true; return c }(),
	}}, day)
	want := []string{"done-today", "half", "never"}
	if !reflect.DeepEqual(v.Today.Batch, want) {
		t.Fatalf("batch = %v, want %v", v.Today.Batch, want)
	}
	if v.Today.DueTotal != 3 {
		t.Fatalf("due total = %d (week-old, never, half)", v.Today.DueTotal)
	}
	if findCompany(t, v, "parked").Due || findCompany(t, v, "six-days").Due || !findCompany(t, v, "week-old").Due {
		t.Fatal("due flags wrong")
	}
}

func TestNextStepSaysWhatIsMissing(t *testing.T) {
	v := Derive(Dataset{Settings: DefaultSettings(), People: []Person{person("p", "")},
		Touches: []Touch{touch("1", "p", "", "comment_post", "2026-11-30")}}, day)
	if got := findPerson(t, v, "p").NextStep; got != "Keep warming: 2 more public touches and 1 reaction from them" {
		t.Fatalf("next step = %q", got)
	}
}

func TestSettingsNormalizedFillsZeroes(t *testing.T) {
	got := Settings{}.Normalized()
	d := DefaultSettings()
	if got.StaleDays != d.StaleDays || got.ResearchCycleDays != 7 || got.Currency != "USD" || got.ResearchRules == "" {
		t.Fatalf("normalized = %+v", got)
	}
	if got.ConnectAfterTouches != 0 {
		t.Fatal("zero touches is a valid threshold and must stay zero")
	}
}

func TestSegments(t *testing.T) {
	for _, s := range []Segment{"dream100", "integrator", "foundation", "industry", "science", "other"} {
		if !s.Valid() {
			t.Errorf("%s must be a segment", s)
		}
	}
	if Segment("vip").Valid() {
		t.Error("an unknown segment is refused")
	}
}
