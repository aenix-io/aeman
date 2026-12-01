package sales

import "testing"

func TestProgressRebuildsEveryWeekFromTheTouchLog(t *testing.T) {
	co := company("c")
	other := Company{ID: "x", Name: "x", Segment: SegmentIntegrator}
	pushed := company("p")
	pushed.Pipedrive = &PipedriveLink{DealID: 1, PushedAt: "2026-11-27T10:00:00Z"}
	d := Dataset{
		Settings:  DefaultSettings(),
		Companies: []Company{co, other, pushed},
		People:    []Person{person("a", "c"), person("b", "c"), person("z", "x"), person("q", "p")},
		Touches: []Touch{
			touch("1", "a", "c", "comment_post", "2026-11-10"), // week of 9 Nov
			touch("2", "a", "c", "connect_sent", "2026-11-17"), // week of 16 Nov
			touch("3", "a", "c", "connect_accepted", "2026-11-18"),
			touch("4", "b", "c", "like", "2026-11-24"),           // week of 23 Nov
			touch("5", "a", "c", "podcast_invite", "2026-11-30"), // this week (30 Nov)
			touch("6", "z", "x", "comment_post", "2026-11-30"),   // another segment
			touch("7", "q", "p", "meeting", "2026-11-25"),
		},
	}
	p := BuildProgress(d, day, "dream100", 4)
	if len(p.Weeks) != 4 || p.Weeks[0].WeekStart != "2026-11-09" || p.Weeks[3].WeekStart != "2026-11-30" {
		t.Fatalf("weeks = %+v", p.Weeks)
	}
	w := func(i int) ProgressWeek { return p.Weeks[i] }
	if w(0).People["warming"] != 1 || w(0).People["cold"] != 2 {
		t.Fatalf("week of 9 Nov, as it stood that Sunday: %+v", w(0).People)
	}
	if w(1).People["connected"] != 1 || w(1).Activity.Connected != 1 || w(1).Activity.ConnectSent != 1 || w(1).Advanced != 1 {
		t.Fatalf("week of 16 Nov: %+v", w(1))
	}
	if w(2).Companies["pipedrive"] != 1 || w(2).Activity.Pushed != 1 || w(2).Activity.Meetings != 1 {
		t.Fatalf("the push counts in the week it happened: %+v", w(2))
	}
	if w(1).Companies["pipedrive"] != 0 {
		t.Fatal("a company is not in Pipedrive before it was pushed")
	}
	if w(3).Activity.GuestInvites != 1 || w(3).Activity.OurTouches != 0 {
		t.Fatalf("this week counts only the segment's own touches: %+v", w(3).Activity)
	}
	if p.Now.Companies != 2 || p.Now.Engaged != 2 || p.Now.Pipedrive != 1 || p.Now.People != 3 {
		t.Fatalf("now = %+v", p.Now)
	}
	var invites ProgressPace
	for _, x := range p.Pace {
		if x.Metric == "guest_invites" {
			invites = x
		}
	}
	// Tuesday: two working days of five have begun.
	if invites.Done != 1 || invites.Target != DefaultSettings().WeeklyTargets.GuestInvites || invites.Expected != float64(invites.Target)*2/5 {
		t.Fatalf("pace = %+v", invites)
	}
}

func TestProgressOfAllSegments(t *testing.T) {
	d := Dataset{Settings: DefaultSettings(), Companies: []Company{company("c"), {ID: "x", Name: "x", Segment: SegmentFoundation}}}
	if p := BuildProgress(d, day, "", 2); p.Now.Companies != 2 || len(p.Weeks) != 2 {
		t.Fatalf("no segment is every segment: %+v", p.Now)
	}
}
