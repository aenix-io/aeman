package sales

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestAnEmptyDatasetSerialisesEmptyListsNotNull(t *testing.T) {
	b, err := json.Marshal(Derive(Dataset{Settings: DefaultSettings()}, day))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"companies", "people", "touches", "signals", "events"} {
		if !strings.Contains(string(b), `"`+key+`":[]`) {
			t.Errorf("%s must be [] for a client that maps over it: %s", key, b)
		}
	}
}

func TestGuestTrack(t *testing.T) {
	cases := []struct {
		name    string
		touches []Touch
		want    PersonStage
	}{
		{"an invitation alone moves nothing", append(connected("p", "c"), touch("g", "p", "c", "podcast_invite", "2026-11-20")), StageConnected},
		{"accepting the podcast makes a guest", append(connected("p", "c"), touch("g", "p", "c", "podcast_accepted", "2026-11-20")), StageGuest},
		{"a published piece in our media makes a guest", []Touch{touch("g", "p", "c", "media_published", "2026-11-20")}, StageGuest},
		{"a guest who is pitched is pitched", []Touch{touch("g", "p", "c", "podcast_recorded", "2026-11-20"), touch("o", "p", "c", "offer", "2026-11-25")}, StagePitched},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := Derive(Dataset{Settings: DefaultSettings(), Companies: []Company{company("c")}, People: []Person{person("p", "c")}, Touches: tc.touches}, day)
			if got := findPerson(t, v, "p").Stage; got != tc.want {
				t.Fatalf("stage = %s, want %s", got, tc.want)
			}
		})
	}
	t.Run("an invitation answers a reason like a message does", func(t *testing.T) {
		v := Derive(Dataset{Settings: DefaultSettings(), Companies: []Company{company("c")}, People: []Person{person("p", "c")},
			Touches: append(connected("p", "c"), touch("g", "p", "c", "media_invite", "2026-11-26")),
			Signals: []Signal{{ID: "s", CompanyID: "c", PersonID: "p", Category: SignalPost, Title: "post", At: "2026-11-25"}}}, day)
		if r := findPerson(t, v, "p").OfferReasons; len(r) != 0 {
			t.Fatalf("reasons = %v", r)
		}
	})
}

func TestPersonAttention(t *testing.T) {
	ready := []Touch{
		touch("1", "p", "c", "comment_post", "2026-11-25"), touch("2", "p", "c", "like", "2026-11-26"),
		touch("3", "p", "c", "same_thread", "2026-11-27"), touch("4", "p", "c", "reacted", "2026-11-28"),
	}
	cases := []struct {
		name    string
		touches []Touch
		signals []Signal
		want    []string
	}{
		{"cold wants nothing yet", nil, nil, []string{}},
		{"ready to connect", ready, nil, []string{AttentionConnect}},
		{"gone quiet", []Touch{touch("1", "p", "c", "comment_post", "2026-11-01")}, nil, []string{AttentionQuiet}},
		{"a reason to write", append(connected("p", "c"), touch("m", "p", "c", "message", "2026-11-28")),
			[]Signal{{ID: "s", CompanyID: "c", PersonID: "p", Category: SignalPost, Title: "post", At: "2026-11-30"}}, []string{AttentionWrite}},
		{"connected a week without an invitation: invite as a guest", append(connected("p", "c"), touch("m", "p", "c", "message", "2026-11-28")), nil, []string{AttentionInviteGuest}},
		{"a commercial answer: push", []Touch{touch("1", "p", "c", "meeting", "2026-11-30")}, nil, []string{AttentionPush}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := Derive(Dataset{Settings: DefaultSettings(), Companies: []Company{company("c")}, People: []Person{person("p", "c")}, Touches: tc.touches, Signals: tc.signals}, day)
			if got := findPerson(t, v, "p").Attention; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("attention = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCompanyAttention(t *testing.T) {
	fresh := func(c Company) Company { c.ResearchedAt, c.PeopleCheckedAt = "2026-11-30", "2026-11-30"; return c }
	cases := []struct {
		name    string
		c       Company
		touches []Touch
		signals []Signal
		want    []string
	}{
		{"never passed: research due", company("c"), nil, nil, []string{AttentionResearch}},
		{"passed this week: nothing", fresh(company("c")), nil, nil, []string{}},
		{"news nobody acted on", fresh(company("c")), []Touch{touch("1", "p", "c", "comment_post", "2026-11-26")},
			[]Signal{{ID: "s", CompanyID: "c", Category: SignalNews, Relevance: 2, Title: "news", At: "2026-11-27"}}, []string{AttentionNews}},
		{"news answered by a later touch", fresh(company("c")), []Touch{touch("1", "p", "c", "comment_company_post", "2026-11-28")},
			[]Signal{{ID: "s", CompanyID: "c", Category: SignalNews, Relevance: 2, Title: "news", At: "2026-11-27"}}, []string{}},
		{"background news needs nothing", fresh(company("c")), []Touch{touch("1", "p", "c", "comment_post", "2026-11-26")},
			[]Signal{{ID: "s", CompanyID: "c", Category: SignalNews, Relevance: 1, Title: "news", At: "2026-11-27"}}, []string{}},
		{"a company that went quiet", fresh(company("c")), []Touch{touch("1", "p", "c", "comment_post", "2026-11-01")}, nil, []string{AttentionQuiet}},
		{"ready for Pipedrive", fresh(company("c")), []Touch{touch("1", "p", "c", "meeting", "2026-11-30")}, nil, []string{AttentionPush}},
		{"parked wants nothing", func() Company { c := company("c"); c.Parked = true; return c }(), []Touch{touch("1", "p", "c", "comment_post", "2026-11-01")}, nil, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := Derive(Dataset{Settings: DefaultSettings(), Companies: []Company{tc.c}, People: []Person{person("p", "c")}, Touches: tc.touches, Signals: tc.signals}, day)
			if got := findCompany(t, v, "c").Attention; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("attention = %v, want %v", got, tc.want)
			}
		})
	}
}
