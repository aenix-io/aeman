package sales

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// PersonStage is the furthest milestone a person's touches reach.
type PersonStage string

// The person stages, in order.
const (
	StageCold       PersonStage = "cold"
	StageWarming    PersonStage = "warming"
	StageReady      PersonStage = "ready"
	StageInvited    PersonStage = "invited"
	StageConnected  PersonStage = "connected"
	StageGuest      PersonStage = "guest"
	StagePitched    PersonStage = "pitched"
	StageReplied    PersonStage = "replied"
	StageCommercial PersonStage = "commercial"
)

// PersonStages lists the stages in order.
var PersonStages = []PersonStage{
	StageCold, StageWarming, StageReady, StageInvited, StageConnected, StageGuest, StagePitched, StageReplied, StageCommercial,
}

// Rank is the stage's place in the order; -1 for an unknown stage.
func (s PersonStage) Rank() int {
	for i, x := range PersonStages {
		if s == x {
			return i
		}
	}
	return -1
}

// CompanyStage is where an account stands.
type CompanyStage string

// The company stages.
const (
	CompanyResearch     CompanyStage = "research"
	CompanyWarming      CompanyStage = "warming"
	CompanyConnected    CompanyStage = "connected"
	CompanyConversation CompanyStage = "conversation"
	CompanyCommercial   CompanyStage = "commercial"
	CompanyPipedrive    CompanyStage = "pipedrive"
	CompanyParked       CompanyStage = "parked"
)

// milestone is the stage a touch kind moves a person to at least; cold for
// a kind that moves nothing (a message keeps a connection warm, no more).
func milestone(k TouchKind) PersonStage {
	switch k {
	case TouchCommentPost, TouchSameThread, TouchCommentCompanyPost, TouchLike, TouchEmail, TouchMet,
		TouchReacted, TouchEngaged:
		return StageWarming
	case TouchConnectSent:
		return StageInvited
	case TouchConnectAccepted:
		return StageConnected
	case TouchPodcastAccepted, TouchPodcastRecorded, TouchMediaAccepted, TouchMediaPublished:
		return StageGuest
	case TouchOffer:
		return StagePitched
	case TouchReplied:
		return StageReplied
	case TouchMeeting, TouchCommercialReply:
		return StageCommercial
	}
	return StageCold
}

// LastTouch is the latest interaction with a person or a company.
type LastTouch struct {
	At       string    `json:"at"`
	By       string    `json:"by,omitempty"`
	Kind     TouchKind `json:"kind"`
	PersonID string    `json:"person_id,omitempty"`
}

// SignalRef points at a signal.
type SignalRef struct {
	ID    string `json:"id"`
	At    string `json:"at"`
	Title string `json:"title"`
}

// PersonView is a person with everything derived about them.
type PersonView struct {
	Person
	Stage          PersonStage `json:"stage"`
	OurTouches     int         `json:"our_touches"`
	TheirReactions int         `json:"their_reactions"`
	LastTouch      *LastTouch  `json:"last_touch,omitempty"`
	QuietDays      *int        `json:"quiet_days"`
	Quiet          bool        `json:"quiet"`
	ReadyToConnect bool        `json:"ready_to_connect"`
	OfferReasons   []string    `json:"offer_reasons"`
	NextStep       string      `json:"next_step"`
	// GuestInvited says we have asked them on the podcast or into our media.
	GuestInvited bool `json:"guest_invited"`
	// ConnectedAt is the day the connection was accepted; "" before.
	ConnectedAt string `json:"connected_at,omitempty"`
	// Attention is what wants doing with them, most urgent first.
	Attention []string `json:"attention"`
}

// CompanyView is a company with everything derived about it.
type CompanyView struct {
	Company
	Stage        CompanyStage `json:"stage"`
	PeopleCount  int          `json:"people_count"`
	EngagedCount int          `json:"engaged_count"`
	LastTouch    *LastTouch   `json:"last_touch,omitempty"`
	QuietDays    *int         `json:"quiet_days"`
	LastSignal   *SignalRef   `json:"last_signal,omitempty"`
	Signals30d   int          `json:"signals_30d"`
	Due          bool         `json:"due"`
	CanPush      bool         `json:"can_push"`
	PushBlocker  string       `json:"push_blocker,omitempty"`
	// Attention is what wants doing with the company, most urgent first.
	Attention []string `json:"attention"`
}

// Offer is a person with reasons to write to them now.
type Offer struct {
	PersonID string   `json:"person_id"`
	Reasons  []string `json:"reasons"`
}

// Today is the day's work.
type Today struct {
	Date string `json:"date"`
	// BatchSize is the effective size; Batch the companies in it (those
	// with a pass made today first, then the due ones, oldest pass first).
	BatchSize int      `json:"batch_size"`
	Batch     []string `json:"batch"`
	DueTotal  int      `json:"due_total"`
	Ready     []string `json:"ready"`
	Offers    []Offer  `json:"offers"`
	Quiet     []string `json:"quiet"`
}

// View is the dataset with every derived field — what the UI draws.
type View struct {
	Settings  Settings      `json:"settings"`
	Companies []CompanyView `json:"companies"`
	People    []PersonView  `json:"people"`
	Touches   []Touch       `json:"touches"`
	Signals   []Signal      `json:"signals"`
	Events    []Event       `json:"events"`
	Today     Today         `json:"today"`
}

// Day parses the day part of a date or timestamp ("2026-12-01",
// "2026-12-01T10:00:00Z", "2026-12-01 10:00:00").
func Day(s string) (time.Time, bool) {
	if len(s) < 10 {
		return time.Time{}, false
	}
	t, err := time.Parse("2006-01-02", s[:10])
	return t, err == nil
}

// dayKey is the comparable day part of a date or timestamp; "" when none.
func dayKey(s string) string {
	if _, ok := Day(s); !ok {
		return ""
	}
	return s[:10]
}

// daysBetween counts whole days from a to b (b later is positive).
func daysBetween(a, b time.Time) int {
	return int(math.Round(b.Sub(a).Hours() / 24))
}

// addDays shifts a day key.
func addDays(today time.Time, n int) string {
	return today.AddDate(0, 0, n).Format("2006-01-02")
}

// Derive computes the view of a dataset on a given day ("YYYY-MM-DD").
func Derive(d Dataset, today string) View {
	st := d.Settings.Normalized()
	now, ok := Day(today)
	if !ok {
		now = time.Now().UTC().Truncate(24 * time.Hour)
		today = now.Format("2006-01-02")
	}
	companies := map[string]*Company{}
	for i := range d.Companies {
		companies[d.Companies[i].ID] = &d.Companies[i]
	}
	touches := append([]Touch(nil), d.Touches...)
	sort.SliceStable(touches, func(i, j int) bool {
		a, b := dayKey(touches[i].At), dayKey(touches[j].At)
		if a != b {
			return a < b
		}
		return touches[i].ID < touches[j].ID
	})
	byPerson := map[string][]Touch{}
	byCompany := map[string][]Touch{}
	for _, t := range touches {
		if t.PersonID != "" {
			byPerson[t.PersonID] = append(byPerson[t.PersonID], t)
		}
		if t.CompanyID != "" {
			byCompany[t.CompanyID] = append(byCompany[t.CompanyID], t)
		}
	}
	var events []Event
	for _, e := range d.Events {
		k := dayKey(e.Date)
		if k != "" && k >= today && k <= addDays(now, st.EventLookaheadDays) {
			events = append(events, e)
		}
	}

	people := make([]PersonView, 0, len(d.People))
	for _, p := range d.People {
		pv := derivePerson(p, byPerson[p.ID], st, now)
		var co *Company
		if p.CompanyID != "" {
			co = companies[p.CompanyID]
		}
		parked := co != nil && co.Parked
		if parked {
			pv.Quiet = false
		}
		if !parked {
			pv.OfferReasons = offerReasons(pv, co, byPerson[p.ID], d.Signals, events, st, now)
		}
		pv.NextStep = nextStep(pv, co, st)
		pv.Attention = personAttention(pv, co, now)
		people = append(people, pv)
	}

	views := make([]CompanyView, 0, len(d.Companies))
	for _, c := range d.Companies {
		views = append(views, deriveCompany(c, people, byCompany[c.ID], d.Signals, st, now))
	}

	return View{
		Settings:  st,
		Companies: views,
		People:    people,
		Touches:   orEmpty(touches),
		Signals:   orEmpty(d.Signals),
		Events:    orEmpty(d.Events),
		Today:     deriveToday(views, people, st, now),
	}
}

// derivePerson counts a person's touches and finds their stage.
func derivePerson(p Person, touches []Touch, st Settings, now time.Time) PersonView {
	pv := PersonView{Person: p, Stage: StageCold, OfferReasons: []string{}}
	for _, t := range touches {
		if t.Kind.public() {
			pv.OurTouches++
		}
		if t.Kind.reaction() {
			pv.TheirReactions++
		}
		if m := milestone(t.Kind); m.Rank() > pv.Stage.Rank() {
			pv.Stage = m
		}
		if t.Kind.Guest() {
			pv.GuestInvited = true
		}
		if t.Kind == TouchConnectAccepted && pv.ConnectedAt == "" {
			pv.ConnectedAt = dayKey(t.At)
		}
		if pv.LastTouch == nil || later(t, *pv.LastTouch) {
			pv.LastTouch = &LastTouch{At: dayKey(t.At), By: t.By, Kind: t.Kind, PersonID: t.PersonID}
		}
	}
	if pv.Stage == StageWarming && pv.OurTouches >= st.ConnectAfterTouches && pv.TheirReactions >= st.ConnectAfterReactions {
		pv.Stage = StageReady
	}
	pv.ReadyToConnect = pv.Stage == StageReady
	if pv.LastTouch != nil {
		if at, ok := Day(pv.LastTouch.At); ok {
			q := daysBetween(at, now)
			if q < 0 {
				q = 0
			}
			pv.QuietDays = &q
			pv.Quiet = q >= st.StaleDays
		}
	}
	return pv
}

// later reports a touch at least as new as the last one seen. Touches are
// walked in (day, id) order — ids are ULIDs and sort by creation — so of two
// touches on one day the one logged later wins.
func later(t Touch, last LastTouch) bool {
	return dayKey(t.At) >= last.At
}

// offerReasons lists why a connected person may be written to now.
func offerReasons(pv PersonView, co *Company, touches []Touch, signals []Signal, events []Event, st Settings, now time.Time) []string {
	reasons := []string{}
	switch pv.Stage {
	case StageConnected, StageGuest, StagePitched, StageReplied:
	default:
		return reasons
	}
	lastSent := ""
	for _, t := range touches {
		if t.Kind.sent() {
			if k := dayKey(t.At); k > lastSent {
				lastSent = k
			}
		}
	}
	from := addDays(now, -st.OfferWindowDays)
	sigs := append([]Signal(nil), signals...)
	sort.SliceStable(sigs, func(i, j int) bool { return dayKey(sigs[i].At) > dayKey(sigs[j].At) })
	for _, s := range sigs {
		k := dayKey(s.At)
		if k == "" || k < from || k <= lastSent {
			continue
		}
		switch {
		case s.PersonID == pv.ID:
			what := string(s.Category)
			if s.Format != "" {
				what = s.Format
			}
			reasons = append(reasons, fmt.Sprintf("Their %s: %s", what, s.Title))
		case co != nil && s.CompanyID == co.ID && s.PersonID == "" && s.Relevance >= 2:
			reasons = append(reasons, "Company news: "+s.Title)
		}
	}
	for _, e := range events {
		added := dayKey(e.CreatedAt)
		if lastSent == "" || (added != "" && lastSent < added) {
			reasons = append(reasons, fmt.Sprintf("Upcoming: %s on %s", e.Name, dayKey(e.Date)))
		}
	}
	return reasons
}

// nextStep is the one thing to do with a person, in words.
func nextStep(pv PersonView, co *Company, st Settings) string {
	if co != nil && co.Parked {
		return "Company parked"
	}
	switch pv.Stage {
	case StageCold:
		return "Comment on one of their posts"
	case StageWarming:
		var need []string
		if n := st.ConnectAfterTouches - pv.OurTouches; n > 0 {
			need = append(need, plural(n, "more public touch", "more public touches"))
		}
		if n := st.ConnectAfterReactions - pv.TheirReactions; n > 0 {
			need = append(need, plural(n, "reaction from them", "reactions from them"))
		}
		return "Keep warming: " + strings.Join(need, " and ")
	case StageReady:
		return "Send a connection request"
	case StageInvited:
		return "Wait for them to accept; stay present in comments"
	case StageConnected, StageGuest:
		if len(pv.OfferReasons) > 0 {
			return "Write with an offer: there is a reason"
		}
		if pv.Stage == StageConnected && !pv.GuestInvited {
			return "Invite them to the podcast or our media; write when a reason appears"
		}
		return "Stay present; write when a reason appears"
	case StagePitched:
		return "Wait for an answer; stay present in comments"
	case StageReplied:
		return "Turn the conversation into a meeting"
	case StageCommercial:
		if co != nil && co.Pipedrive != nil {
			return "In Pipedrive"
		}
		return "Push the company to Pipedrive"
	}
	return ""
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// deriveCompany finds a company's stage, its latest touch and signal, and
// whether it may be pushed.
func deriveCompany(c Company, people []PersonView, touches []Touch, signals []Signal, st Settings, now time.Time) CompanyView {
	cv := CompanyView{Company: c, Stage: CompanyResearch}
	best := StageCold
	for _, p := range people {
		if p.CompanyID != c.ID {
			continue
		}
		cv.PeopleCount++
		if p.Stage.Rank() >= StageWarming.Rank() {
			cv.EngagedCount++
		}
		if p.Stage.Rank() > best.Rank() {
			best = p.Stage
		}
	}
	for _, t := range touches {
		if t.PersonID == "" && best.Rank() < StageWarming.Rank() {
			best = StageWarming
		}
		if cv.LastTouch == nil || later(t, *cv.LastTouch) {
			cv.LastTouch = &LastTouch{At: dayKey(t.At), By: t.By, Kind: t.Kind, PersonID: t.PersonID}
		}
	}
	if cv.LastTouch != nil {
		if at, ok := Day(cv.LastTouch.At); ok {
			q := daysBetween(at, now)
			if q < 0 {
				q = 0
			}
			cv.QuietDays = &q
		}
	}
	switch {
	case c.Parked:
		cv.Stage = CompanyParked
	case c.Pipedrive != nil:
		cv.Stage = CompanyPipedrive
	case best == StageCommercial:
		cv.Stage = CompanyCommercial
	case best == StagePitched || best == StageReplied:
		cv.Stage = CompanyConversation
	case best == StageInvited || best == StageConnected || best == StageGuest:
		cv.Stage = CompanyConnected
	case best == StageWarming || best == StageReady:
		cv.Stage = CompanyWarming
	}
	from := addDays(now, -30)
	for _, s := range signals {
		if s.CompanyID != c.ID {
			continue
		}
		k := dayKey(s.At)
		if k >= from {
			cv.Signals30d++
		}
		if cv.LastSignal == nil || k > cv.LastSignal.At {
			cv.LastSignal = &SignalRef{ID: s.ID, At: k, Title: s.Title}
		}
	}
	cv.Due = !c.Parked && (passDue(c.ResearchedAt, st, now) || passDue(c.PeopleCheckedAt, st, now))
	cv.CanPush, cv.PushBlocker = canPush(c, best)
	cv.Attention = companyAttention(cv, touches, signals, st, now)
	return cv
}

// canPush is the hand-over rule: a company goes to Pipedrive only after a
// commercial answer from one of its people.
func canPush(c Company, best PersonStage) (bool, string) {
	switch {
	case c.Pipedrive != nil:
		return false, "Already in Pipedrive"
	case c.Segment == SegmentFoundation:
		return false, "Foundations are relationships, not deals"
	case best != StageCommercial:
		return false, "No commercial answer yet: someone here has to book a meeting or ask for a proposal first"
	}
	return true, ""
}

// CanPush applies the hand-over rule to a company in a view.
func (v View) CanPush(companyID string) (CompanyView, bool, string) {
	for _, c := range v.Companies {
		if c.ID == companyID {
			return c, c.CanPush, c.PushBlocker
		}
	}
	return CompanyView{}, false, "No such company"
}

// passDue reports a pass missing or older than the cycle.
func passDue(day string, st Settings, now time.Time) bool {
	k := dayKey(day)
	return k == "" || k <= addDays(now, -st.ResearchCycleDays)
}

// BatchSize is the effective daily batch for a number of active companies.
func BatchSize(st Settings, active int) int {
	if st.BatchSize > 0 {
		return st.BatchSize
	}
	n := (active + 4) / 5
	if n < 20 {
		n = 20
	}
	if n > 30 {
		n = 30
	}
	return n
}

// deriveToday builds the day's batch and lists.
func deriveToday(companies []CompanyView, people []PersonView, st Settings, now time.Time) Today {
	today := now.Format("2006-01-02")
	t := Today{Date: today, Batch: []string{}, Ready: []string{}, Offers: []Offer{}, Quiet: []string{}}
	active := 0
	var doneToday, due []CompanyView
	for _, c := range companies {
		if c.Parked {
			continue
		}
		active++
		if dayKey(c.ResearchedAt) == today || dayKey(c.PeopleCheckedAt) == today {
			doneToday = append(doneToday, c)
			continue
		}
		if c.Due {
			due = append(due, c)
		}
	}
	t.BatchSize = BatchSize(st, active)
	t.DueTotal = len(due)
	sort.SliceStable(doneToday, func(i, j int) bool { return lessName(doneToday[i].Name, doneToday[j].Name) })
	sort.SliceStable(due, func(i, j int) bool {
		a, b := oldestPass(due[i].Company), oldestPass(due[j].Company)
		if a != b {
			return a < b
		}
		return lessName(due[i].Name, due[j].Name)
	})
	for _, c := range doneToday {
		t.Batch = append(t.Batch, c.ID)
	}
	for _, c := range due {
		if len(t.Batch) >= t.BatchSize {
			break
		}
		t.Batch = append(t.Batch, c.ID)
	}

	ready := []PersonView{}
	quiet := []PersonView{}
	for _, p := range people {
		if p.ReadyToConnect && p.NextStep != "Company parked" {
			ready = append(ready, p)
		}
		if p.Quiet {
			quiet = append(quiet, p)
		}
		if len(p.OfferReasons) > 0 {
			t.Offers = append(t.Offers, Offer{PersonID: p.ID, Reasons: p.OfferReasons})
		}
	}
	sort.SliceStable(ready, func(i, j int) bool {
		if ready[i].TheirReactions != ready[j].TheirReactions {
			return ready[i].TheirReactions > ready[j].TheirReactions
		}
		return lessName(ready[i].Name, ready[j].Name)
	})
	sort.SliceStable(quiet, func(i, j int) bool {
		if *quiet[i].QuietDays != *quiet[j].QuietDays {
			return *quiet[i].QuietDays > *quiet[j].QuietDays
		}
		return lessName(quiet[i].Name, quiet[j].Name)
	})
	for _, p := range ready {
		t.Ready = append(t.Ready, p.ID)
	}
	for _, p := range quiet {
		t.Quiet = append(t.Quiet, p.ID)
	}
	return t
}

// oldestPass is the earlier of a company's two passes; "" (never) sorts first.
func oldestPass(c Company) string {
	a, b := dayKey(c.ResearchedAt), dayKey(c.PeopleCheckedAt)
	if a < b {
		return a
	}
	return b
}

func lessName(a, b string) bool { return strings.ToLower(a) < strings.ToLower(b) }

// orEmpty keeps a list a list on the wire: a client maps over it.
func orEmpty[T any](xs []T) []T {
	if xs == nil {
		return []T{}
	}
	return xs
}

// The attention codes: what wants doing, for a ring on the map and a filter
// in the lists. A person's and a company's are listed most urgent first.
const (
	AttentionPush        = "push"         // a commercial answer: hand the company to Pipedrive
	AttentionWrite       = "write"        // a reason to write an offer
	AttentionConnect     = "connect"      // ready for the connection request
	AttentionInviteGuest = "invite_guest" // connected a week, never asked on the podcast or into our media
	AttentionQuiet       = "quiet"        // nothing for stale_days
	AttentionNews        = "news"         // relevant company news nobody acted on
	AttentionResearch    = "research"     // the weekly pass is due
)

// guestInviteAfterDays is how long a connection settles before the
// invitation to our podcast or media is suggested.
const guestInviteAfterDays = 7

// personAttention lists what wants doing with a person.
func personAttention(pv PersonView, co *Company, now time.Time) []string {
	out := []string{}
	if co != nil && co.Parked {
		return out
	}
	if pv.Stage == StageCommercial && (co == nil || co.Pipedrive == nil) && co != nil {
		out = append(out, AttentionPush)
	}
	if len(pv.OfferReasons) > 0 {
		out = append(out, AttentionWrite)
	}
	if pv.ReadyToConnect {
		out = append(out, AttentionConnect)
	}
	if pv.Stage == StageConnected && !pv.GuestInvited && len(pv.OfferReasons) == 0 && pv.ConnectedAt != "" &&
		pv.ConnectedAt <= addDays(now, -guestInviteAfterDays) {
		out = append(out, AttentionInviteGuest)
	}
	if pv.Quiet {
		out = append(out, AttentionQuiet)
	}
	return out
}

// companyAttention lists what wants doing with a company.
func companyAttention(cv CompanyView, touches []Touch, signals []Signal, st Settings, now time.Time) []string {
	out := []string{}
	if cv.Parked {
		return out
	}
	if cv.CanPush {
		out = append(out, AttentionPush)
	}
	lastTouch := ""
	for _, t := range touches {
		if k := dayKey(t.At); k > lastTouch {
			lastTouch = k
		}
	}
	from := addDays(now, -st.OfferWindowDays)
	for _, s := range signals {
		k := dayKey(s.At)
		if s.CompanyID == cv.ID && s.Relevance >= 2 && k >= from && k > lastTouch {
			out = append(out, AttentionNews)
			break
		}
	}
	if cv.Due {
		out = append(out, AttentionResearch)
	}
	if cv.QuietDays != nil && *cv.QuietDays >= st.StaleDays && cv.Pipedrive == nil {
		out = append(out, AttentionQuiet)
	}
	return out
}
