package sales

import (
	"sort"
	"time"
)

// Progress is how the outreach moves: every week rebuilt from the touch log
// (a stage is derived from touches, so the past is re-derivable exactly),
// the picture now, and this week's pace against the weekly targets.

// ProgressActivity counts one week's touches by what they were.
type ProgressActivity struct {
	OurTouches   int `json:"our_touches"`
	Reactions    int `json:"reactions"`
	ConnectSent  int `json:"connect_sent"`
	Connected    int `json:"connected"`
	GuestInvites int `json:"guest_invites"`
	Guests       int `json:"guests"`
	Offers       int `json:"offers"`
	Replies      int `json:"replies"`
	Meetings     int `json:"meetings"`
	Pushed       int `json:"pushed"`
}

// ProgressWeek is one week (Monday to Sunday): the stages as they stood on
// its last day, what was done in it, and how many people moved up.
type ProgressWeek struct {
	WeekStart string           `json:"week_start"`
	People    map[string]int   `json:"people"`
	Companies map[string]int   `json:"companies"`
	Activity  ProgressActivity `json:"activity"`
	Advanced  int              `json:"advanced"`
}

// ProgressNow is the segment as it stands.
type ProgressNow struct {
	Companies    int            `json:"companies"`
	Engaged      int            `json:"engaged"`      // a person at warming or beyond
	Connected    int            `json:"connected"`    // a person connected or beyond
	Conversation int            `json:"conversation"` // pitched or replied
	Commercial   int            `json:"commercial"`
	Pipedrive    int            `json:"pipedrive"`
	OnSchedule   int            `json:"on_schedule"` // both passes within the cycle
	People       int            `json:"people"`
	Guests       int            `json:"guests"`
	ByStage      map[string]int `json:"by_stage"`
}

// ProgressPace is one weekly target against this week so far.
type ProgressPace struct {
	Metric   string  `json:"metric"`
	Done     int     `json:"done"`
	Target   int     `json:"target"`
	Expected float64 `json:"expected"` // the target's share for the working days begun
}

// ProgressMover is a person who moved up this week.
type ProgressMover struct {
	PersonID string `json:"person_id"`
	From     string `json:"from"`
	To       string `json:"to"`
}

// Progress is the progress tab.
type Progress struct {
	Segment string          `json:"segment"`
	Weeks   []ProgressWeek  `json:"weeks"`
	Now     ProgressNow     `json:"now"`
	Pace    []ProgressPace  `json:"pace"`
	Movers  []ProgressMover `json:"movers"`
}

// BuildProgress rebuilds the last weeks of a segment ("" = every segment)
// as of today.
func BuildProgress(d Dataset, today, segment string, weeks int) Progress {
	now, ok := Day(today)
	if !ok {
		now = time.Now().UTC().Truncate(24 * time.Hour)
	}
	if weeks <= 0 {
		weeks = 12
	}
	seg := segmentOnly(d, segment)
	first := weekStart(now).AddDate(0, 0, -7*(weeks-1))
	p := Progress{Segment: segment, Weeks: make([]ProgressWeek, 0, weeks), Pace: []ProgressPace{}, Movers: []ProgressMover{}}

	prev := asOf(seg, first.AddDate(0, 0, -1))
	for i := 0; i < weeks; i++ {
		start := first.AddDate(0, 0, 7*i)
		end := start.AddDate(0, 0, 6)
		v := asOf(seg, end)
		w := ProgressWeek{WeekStart: start.Format("2006-01-02"), People: map[string]int{}, Companies: map[string]int{}}
		for _, s := range PersonStages {
			w.People[string(s)] = 0
		}
		for _, pv := range v.People {
			w.People[string(pv.Stage)]++
		}
		for _, cv := range v.Companies {
			w.Companies[string(cv.Stage)]++
		}
		w.Activity = activity(seg, start.Format("2006-01-02"), end.Format("2006-01-02"))
		before := map[string]PersonStage{}
		for _, pv := range prev.People {
			before[pv.ID] = pv.Stage
		}
		for _, pv := range v.People {
			if pv.Stage.Rank() > before[pv.ID].Rank() && before[pv.ID] != "" {
				w.Advanced++
				if i == weeks-1 {
					p.Movers = append(p.Movers, ProgressMover{PersonID: pv.ID, From: string(before[pv.ID]), To: string(pv.Stage)})
				}
			}
		}
		p.Weeks = append(p.Weeks, w)
		prev = v
	}
	sort.SliceStable(p.Movers, func(i, j int) bool {
		return PersonStage(p.Movers[i].To).Rank() > PersonStage(p.Movers[j].To).Rank()
	})

	cur := Derive(seg, now.Format("2006-01-02"))
	p.Now = nowOf(cur)
	thisWeek := p.Weeks[len(p.Weeks)-1].Activity
	begun := int(now.Weekday()+6)%7 + 1 // Monday 1 … Sunday 7
	if begun > 5 {
		begun = 5
	}
	t := seg.Settings.Normalized().WeeklyTargets
	for _, x := range []struct {
		metric       string
		done, target int
	}{
		{"touches", thisWeek.OurTouches, t.Touches},
		{"connections", thisWeek.Connected, t.Connections},
		{"guest_invites", thisWeek.GuestInvites, t.GuestInvites},
		{"offers", thisWeek.Offers, t.Offers},
		{"meetings", thisWeek.Meetings, t.Meetings},
	} {
		p.Pace = append(p.Pace, ProgressPace{Metric: x.metric, Done: x.done, Target: x.target, Expected: float64(x.target) * float64(begun) / 5})
	}
	return p
}

// segmentOnly keeps the companies of a segment, their current people and
// the touches and signals about them.
func segmentOnly(d Dataset, segment string) Dataset {
	if segment == "" {
		return d
	}
	out := Dataset{Settings: d.Settings, Events: d.Events}
	in := map[string]bool{}
	for _, c := range d.Companies {
		if string(c.Segment) == segment {
			in[c.ID] = true
			out.Companies = append(out.Companies, c)
		}
	}
	people := map[string]bool{}
	for _, p := range d.People {
		if in[p.CompanyID] {
			people[p.ID] = true
			out.People = append(out.People, p)
		}
	}
	for _, t := range d.Touches {
		if in[t.CompanyID] || people[t.PersonID] {
			out.Touches = append(out.Touches, t)
		}
	}
	for _, s := range d.Signals {
		if in[s.CompanyID] {
			out.Signals = append(out.Signals, s)
		}
	}
	return out
}

// asOf derives the dataset as it stood at the end of a day: the touches up
// to it, a hand-over only once it happened.
func asOf(d Dataset, end time.Time) View {
	day := end.Format("2006-01-02")
	past := Dataset{Settings: d.Settings, People: d.People, Events: d.Events}
	for _, c := range d.Companies {
		if c.Pipedrive != nil && dayKey(c.Pipedrive.PushedAt) > day {
			c.Pipedrive = nil
		}
		past.Companies = append(past.Companies, c)
	}
	for _, t := range d.Touches {
		if dayKey(t.At) <= day {
			past.Touches = append(past.Touches, t)
		}
	}
	for _, s := range d.Signals {
		if dayKey(s.At) <= day {
			past.Signals = append(past.Signals, s)
		}
	}
	return Derive(past, day)
}

// activity counts the touches of [from, to] by kind, and the hand-overs.
func activity(d Dataset, from, to string) ProgressActivity {
	var a ProgressActivity
	for _, t := range d.Touches {
		k := dayKey(t.At)
		if k < from || k > to {
			continue
		}
		if t.Kind.public() {
			a.OurTouches++
		}
		if t.Kind.reaction() {
			a.Reactions++
		}
		switch t.Kind {
		case TouchConnectSent:
			a.ConnectSent++
		case TouchConnectAccepted:
			a.Connected++
		case TouchPodcastInvite, TouchMediaInvite:
			a.GuestInvites++
		case TouchPodcastAccepted, TouchMediaAccepted:
			a.Guests++
		case TouchOffer:
			a.Offers++
		case TouchReplied:
			a.Replies++
		case TouchMeeting, TouchCommercialReply:
			a.Meetings++
		}
	}
	for _, c := range d.Companies {
		if c.Pipedrive != nil {
			if k := dayKey(c.Pipedrive.PushedAt); k >= from && k <= to {
				a.Pushed++
			}
		}
	}
	return a
}

// nowOf summarises a view.
func nowOf(v View) ProgressNow {
	n := ProgressNow{ByStage: map[string]int{}}
	for _, s := range PersonStages {
		n.ByStage[string(s)] = 0
	}
	for _, c := range v.Companies {
		if c.Parked {
			continue
		}
		n.Companies++
		if c.EngagedCount > 0 {
			n.Engaged++
		}
		switch c.Stage {
		case CompanyConnected:
			n.Connected++
		case CompanyConversation:
			n.Connected++
			n.Conversation++
		case CompanyCommercial:
			n.Connected++
			n.Conversation++
			n.Commercial++
		case CompanyPipedrive:
			n.Connected++
			n.Conversation++
			n.Commercial++
			n.Pipedrive++
		}
		if !c.Due {
			n.OnSchedule++
		}
	}
	for _, p := range v.People {
		n.People++
		n.ByStage[string(p.Stage)]++
		if p.Stage.Rank() >= StageGuest.Rank() && p.GuestInvited {
			n.Guests++
		}
	}
	return n
}
