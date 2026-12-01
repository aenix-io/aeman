// Package sales is the pure domain of aeman's sales module: the companies and
// people of an account-based outreach, the touches made with them, the market
// signals around them, and the rules that derive where each person and company
// stands — what is due today, who is ready to connect, who has a reason for an
// offer, who has gone quiet, and when a company may be handed to Pipedrive.
// No I/O: the store, the HTTP surface and the Pipedrive client live elsewhere
// and all call these rules. Design: docs/design/sales.md.
package sales

import (
	"strings"
)

// Segment is the kind of account a company is.
type Segment string

// The segments.
const (
	SegmentDream100   Segment = "dream100"
	SegmentIntegrator Segment = "integrator"
	SegmentFoundation Segment = "foundation"
	SegmentIndustry   Segment = "industry"
	SegmentScience    Segment = "science"
	SegmentOther      Segment = "other"
)

// Segments lists every segment in display order.
var Segments = []Segment{SegmentDream100, SegmentIntegrator, SegmentFoundation, SegmentIndustry, SegmentScience, SegmentOther}

// Valid reports whether s is a known segment.
func (s Segment) Valid() bool {
	for _, k := range Segments {
		if s == k {
			return true
		}
	}
	return false
}

// Role is a person's place in the buying centre.
type Role string

// The roles.
const (
	RoleChampion      Role = "champion"
	RoleDecisionMaker Role = "decision_maker"
	RoleTechnical     Role = "technical"
	RoleInfluencer    Role = "influencer"
	RoleUser          Role = "user"
	RoleOther         Role = "other"
)

// Roles lists every role.
var Roles = []Role{RoleChampion, RoleDecisionMaker, RoleTechnical, RoleInfluencer, RoleUser, RoleOther}

// Valid reports whether r is empty or a known role.
func (r Role) Valid() bool {
	if r == "" {
		return true
	}
	for _, k := range Roles {
		if r == k {
			return true
		}
	}
	return false
}

// PipedriveLink records the hand-over of a company to Pipedrive.
type PipedriveLink struct {
	OrgID    int64  `yaml:"org_id,omitempty" json:"org_id,omitempty"`
	DealID   int64  `yaml:"deal_id,omitempty" json:"deal_id,omitempty"`
	PushedAt string `yaml:"pushed_at,omitempty" json:"pushed_at,omitempty"`
	PushedBy string `yaml:"pushed_by,omitempty" json:"pushed_by,omitempty"`
}

// Company is one target account.
type Company struct {
	ID       string   `yaml:"-" json:"id"`
	Name     string   `yaml:"name" json:"name"`
	Domain   string   `yaml:"domain,omitempty" json:"domain,omitempty"`
	LinkedIn string   `yaml:"linkedin,omitempty" json:"linkedin,omitempty"`
	Segment  Segment  `yaml:"segment" json:"segment"`
	Tier     int      `yaml:"tier,omitempty" json:"tier,omitempty"`
	Owner    string   `yaml:"owner,omitempty" json:"owner,omitempty"`
	Tags     []string `yaml:"tags,omitempty" json:"tags,omitempty"`
	Notes    string   `yaml:"notes,omitempty" json:"notes,omitempty"`
	ApolloID string   `yaml:"apollo_id,omitempty" json:"apollo_id,omitempty"`
	Parked   bool     `yaml:"parked,omitempty" json:"parked,omitempty"`
	// ResearchedAt is the day of the latest research pass (an agent's),
	// PeopleCheckedAt the day of the latest manual pass over its people.
	ResearchedAt    string         `yaml:"researched_at,omitempty" json:"researched_at,omitempty"`
	ResearchNote    string         `yaml:"research_note,omitempty" json:"research_note,omitempty"`
	PeopleCheckedAt string         `yaml:"people_checked_at,omitempty" json:"people_checked_at,omitempty"`
	Pipedrive       *PipedriveLink `yaml:"pipedrive,omitempty" json:"pipedrive,omitempty"`
	CreatedAt       string         `yaml:"created_at,omitempty" json:"created_at,omitempty"`
	CreatedBy       string         `yaml:"created_by,omitempty" json:"created_by,omitempty"`
	// Extra keeps the keys this version does not know, so a rewrite by an
	// older server never drops a newer writer's fields.
	Extra map[string]any `yaml:",inline" json:"-"`
}

// Employment is one company a person has left.
type Employment struct {
	CompanyID   string `yaml:"company_id,omitempty" json:"company_id,omitempty"`
	CompanyName string `yaml:"company_name" json:"company_name"`
	Title       string `yaml:"title,omitempty" json:"title,omitempty"`
	Until       string `yaml:"until,omitempty" json:"until,omitempty"`
}

// Person is one contact.
type Person struct {
	ID    string `yaml:"-" json:"id"`
	Name  string `yaml:"name" json:"name"`
	Title string `yaml:"title,omitempty" json:"title,omitempty"`
	// CompanyID is the tracked company they work at now; Employer names an
	// untracked current employer instead.
	CompanyID string         `yaml:"company_id,omitempty" json:"company_id,omitempty"`
	Employer  string         `yaml:"employer,omitempty" json:"employer,omitempty"`
	Role      Role           `yaml:"role,omitempty" json:"role,omitempty"`
	LinkedIn  string         `yaml:"linkedin,omitempty" json:"linkedin,omitempty"`
	Email     string         `yaml:"email,omitempty" json:"email,omitempty"`
	Location  string         `yaml:"location,omitempty" json:"location,omitempty"`
	ApolloID  string         `yaml:"apollo_id,omitempty" json:"apollo_id,omitempty"`
	Owner     string         `yaml:"owner,omitempty" json:"owner,omitempty"`
	Notes     string         `yaml:"notes,omitempty" json:"notes,omitempty"`
	Alumni    bool           `yaml:"alumni,omitempty" json:"alumni,omitempty"`
	History   []Employment   `yaml:"history,omitempty" json:"history,omitempty"`
	CreatedAt string         `yaml:"created_at,omitempty" json:"created_at,omitempty"`
	CreatedBy string         `yaml:"created_by,omitempty" json:"created_by,omitempty"`
	Extra     map[string]any `yaml:",inline" json:"-"`
}

// TouchKind is what one interaction was.
type TouchKind string

// The touch kinds; docs/design/sales.md has the table of what each counts as.
const (
	TouchCommentPost        TouchKind = "comment_post"
	TouchSameThread         TouchKind = "same_thread"
	TouchCommentCompanyPost TouchKind = "comment_company_post"
	TouchLike               TouchKind = "like"
	TouchEmail              TouchKind = "email"
	TouchMet                TouchKind = "met"
	TouchReacted            TouchKind = "reacted"
	TouchEngaged            TouchKind = "engaged"
	TouchConnectSent        TouchKind = "connect_sent"
	TouchConnectAccepted    TouchKind = "connect_accepted"
	TouchMessage            TouchKind = "message"
	TouchOffer              TouchKind = "offer"
	TouchReplied            TouchKind = "replied"
	TouchMeeting            TouchKind = "meeting"
	TouchCommercialReply    TouchKind = "commercial_reply"
	// The guest track: our podcast and our media. An invitation is ours; an
	// acceptance theirs; a recording or a publication both.
	TouchPodcastInvite   TouchKind = "podcast_invite"
	TouchPodcastAccepted TouchKind = "podcast_accepted"
	TouchPodcastRecorded TouchKind = "podcast_recorded"
	TouchMediaInvite     TouchKind = "media_invite"
	TouchMediaAccepted   TouchKind = "media_accepted"
	TouchMediaPublished  TouchKind = "media_published"
)

// TouchKinds lists every kind in the order a person meets them.
var TouchKinds = []TouchKind{
	TouchCommentPost, TouchSameThread, TouchCommentCompanyPost, TouchLike, TouchEmail, TouchMet,
	TouchReacted, TouchEngaged, TouchConnectSent, TouchConnectAccepted, TouchMessage, TouchOffer,
	TouchReplied, TouchMeeting, TouchCommercialReply,
	TouchPodcastInvite, TouchPodcastAccepted, TouchPodcastRecorded, TouchMediaInvite, TouchMediaAccepted, TouchMediaPublished,
}

// Valid reports whether k is a known kind.
func (k TouchKind) Valid() bool {
	for _, x := range TouchKinds {
		if k == x {
			return true
		}
	}
	return false
}

// Ours reports a touch we made (as opposed to one of theirs). A meeting in
// person is both.
func (k TouchKind) Ours() bool {
	switch k {
	case TouchCommentPost, TouchSameThread, TouchCommentCompanyPost, TouchLike, TouchEmail, TouchMet,
		TouchConnectSent, TouchMessage, TouchOffer, TouchPodcastInvite, TouchMediaInvite,
		TouchPodcastRecorded, TouchMediaPublished:
		return true
	}
	return false
}

// Guest reports a touch of the guest track (our podcast, our media).
func (k TouchKind) Guest() bool {
	switch k {
	case TouchPodcastInvite, TouchPodcastAccepted, TouchPodcastRecorded, TouchMediaInvite, TouchMediaAccepted, TouchMediaPublished:
		return true
	}
	return false
}

// sent reports a direct message of ours: what answers a reason to write.
func (k TouchKind) sent() bool {
	switch k {
	case TouchMessage, TouchOffer, TouchPodcastInvite, TouchMediaInvite:
		return true
	}
	return false
}

// public reports a touch that counts toward "ready to connect" on our side.
func (k TouchKind) public() bool {
	switch k {
	case TouchCommentPost, TouchSameThread, TouchCommentCompanyPost, TouchLike, TouchEmail, TouchMet:
		return true
	}
	return false
}

// reaction reports a touch that counts as their reaction.
func (k TouchKind) reaction() bool {
	switch k {
	case TouchReacted, TouchEngaged, TouchMet, TouchReplied,
		TouchPodcastAccepted, TouchPodcastRecorded, TouchMediaAccepted, TouchMediaPublished:
		return true
	}
	return false
}

// Touch is one interaction with a person or with a company's page.
type Touch struct {
	ID        string         `yaml:"-" json:"id"`
	At        string         `yaml:"at" json:"at"`
	Kind      TouchKind      `yaml:"kind" json:"kind"`
	PersonID  string         `yaml:"person_id,omitempty" json:"person_id,omitempty"`
	CompanyID string         `yaml:"company_id,omitempty" json:"company_id,omitempty"`
	By        string         `yaml:"by,omitempty" json:"by,omitempty"`
	URL       string         `yaml:"url,omitempty" json:"url,omitempty"`
	Note      string         `yaml:"note,omitempty" json:"note,omitempty"`
	Extra     map[string]any `yaml:",inline" json:"-"`
}

// SignalCategory is what a signal is about.
type SignalCategory string

// The categories.
const (
	SignalNews        SignalCategory = "news"
	SignalFunding     SignalCategory = "funding"
	SignalHiring      SignalCategory = "hiring"
	SignalLeadership  SignalCategory = "leadership"
	SignalProduct     SignalCategory = "product"
	SignalPartnership SignalCategory = "partnership"
	SignalEvent       SignalCategory = "event"
	SignalPost        SignalCategory = "post"
	SignalAppearance  SignalCategory = "appearance"
	SignalOther       SignalCategory = "other"
)

// SignalCategories lists every category.
var SignalCategories = []SignalCategory{
	SignalNews, SignalFunding, SignalHiring, SignalLeadership, SignalProduct,
	SignalPartnership, SignalEvent, SignalPost, SignalAppearance, SignalOther,
}

// Valid reports whether c is a known category.
func (c SignalCategory) Valid() bool {
	for _, x := range SignalCategories {
		if c == x {
			return true
		}
	}
	return false
}

// AppearanceFormats are the formats of a public appearance.
var AppearanceFormats = []string{"talk", "podcast", "article", "webinar", "interview", "video"}

// Signal is a market signal about a company or a public appearance by one of
// its people.
type Signal struct {
	ID         string         `yaml:"-" json:"id"`
	At         string         `yaml:"at" json:"at"`
	CompanyID  string         `yaml:"company_id" json:"company_id"`
	PersonID   string         `yaml:"person_id,omitempty" json:"person_id,omitempty"`
	PersonName string         `yaml:"person_name,omitempty" json:"person_name,omitempty"`
	Category   SignalCategory `yaml:"category" json:"category"`
	Format     string         `yaml:"format,omitempty" json:"format,omitempty"`
	Venue      string         `yaml:"venue,omitempty" json:"venue,omitempty"`
	Title      string         `yaml:"title" json:"title"`
	URL        string         `yaml:"url,omitempty" json:"url,omitempty"`
	Summary    string         `yaml:"summary,omitempty" json:"summary,omitempty"`
	Relevance  int            `yaml:"relevance,omitempty" json:"relevance,omitempty"`
	Source     string         `yaml:"source,omitempty" json:"source,omitempty"`
	By         string         `yaml:"by,omitempty" json:"by,omitempty"`
	CreatedAt  string         `yaml:"created_at,omitempty" json:"created_at,omitempty"`
	Extra      map[string]any `yaml:",inline" json:"-"`
}

// Event is an event of ours.
type Event struct {
	ID        string         `yaml:"-" json:"id"`
	Name      string         `yaml:"name" json:"name"`
	Date      string         `yaml:"date" json:"date"`
	EndDate   string         `yaml:"end_date,omitempty" json:"end_date,omitempty"`
	Location  string         `yaml:"location,omitempty" json:"location,omitempty"`
	URL       string         `yaml:"url,omitempty" json:"url,omitempty"`
	Topics    []string       `yaml:"topics,omitempty" json:"topics,omitempty"`
	Notes     string         `yaml:"notes,omitempty" json:"notes,omitempty"`
	CreatedAt string         `yaml:"created_at,omitempty" json:"created_at,omitempty"`
	Extra     map[string]any `yaml:",inline" json:"-"`
}

// PipedriveSettings names where a pushed deal lands.
type PipedriveSettings struct {
	PipelineID      int64  `yaml:"pipeline_id,omitempty" json:"pipeline_id,omitempty"`
	StageID         int64  `yaml:"stage_id,omitempty" json:"stage_id,omitempty"`
	DealTitleSuffix string `yaml:"deal_title_suffix,omitempty" json:"deal_title_suffix,omitempty"`
}

// Settings are the module's thresholds and rules, kept in sales.yaml.
type Settings struct {
	StaleDays             int `yaml:"stale_days" json:"stale_days"`
	ConnectAfterTouches   int `yaml:"connect_after_touches" json:"connect_after_touches"`
	ConnectAfterReactions int `yaml:"connect_after_reactions" json:"connect_after_reactions"`
	// BatchSize is the companies due per day; 0 is automatic (a fifth of
	// the active companies, between 20 and 30).
	BatchSize          int                `yaml:"batch_size" json:"batch_size"`
	ResearchCycleDays  int                `yaml:"research_cycle_days" json:"research_cycle_days"`
	OfferWindowDays    int                `yaml:"offer_window_days" json:"offer_window_days"`
	EventLookaheadDays int                `yaml:"event_lookahead_days" json:"event_lookahead_days"`
	ResearchRules      string             `yaml:"research_rules" json:"research_rules"`
	Currency           string             `yaml:"currency" json:"currency"`
	FX                 map[string]float64 `yaml:"fx,omitempty" json:"fx,omitempty"`
	Pipedrive          PipedriveSettings  `yaml:"pipedrive" json:"pipedrive"`
	// WeeklyTargets are what a week of outreach should add up to; the
	// progress tab measures the pace against them. Zero is no target.
	WeeklyTargets WeeklyTargets  `yaml:"weekly_targets" json:"weekly_targets"`
	Extra         map[string]any `yaml:",inline" json:"-"`
}

// WeeklyTargets are a week's goals for the outreach.
type WeeklyTargets struct {
	Touches      int `yaml:"touches" json:"touches"`
	Connections  int `yaml:"connections" json:"connections"`
	GuestInvites int `yaml:"guest_invites" json:"guest_invites"`
	Offers       int `yaml:"offers" json:"offers"`
	Meetings     int `yaml:"meetings" json:"meetings"`
}

// DefaultResearchRules is what an agent is told to look for when sales.yaml
// says nothing else.
const DefaultResearchRules = `For each company, look at the last 30 days only and record what is new since the URLs already on record:
- company news: product launches, partnerships, acquisitions, funding, layoffs, new regions or data centres;
- infrastructure signals: VMware exit or Broadcom licensing, Kubernetes, OpenStack, private or sovereign cloud, GPU and AI infrastructure, managed databases;
- hiring for platform, cloud, Kubernetes, SRE or infrastructure roles;
- leadership changes in IT, infrastructure, cloud or platform;
- talks, podcasts, articles, webinars and interviews by the company's key people, and by every person on record for it (category appearance, with format and venue).
Give each signal a one-sentence summary saying why it matters for selling a Kubernetes-based cloud platform, and a relevance from 1 (background) to 3 (a reason to write today).
Record nothing you cannot link to a source. Close every company with sales_mark_researched, with a one-line note, even when nothing new was found.`

// DefaultSettings are the settings of a fresh sales repository.
func DefaultSettings() Settings {
	return Settings{
		StaleDays:             14,
		ConnectAfterTouches:   3,
		ConnectAfterReactions: 1,
		BatchSize:             0,
		ResearchCycleDays:     7,
		OfferWindowDays:       14,
		EventLookaheadDays:    30,
		ResearchRules:         DefaultResearchRules,
		Currency:              "USD",
		FX:                    map[string]float64{"EUR": 1.08, "GBP": 1.27, "CHF": 1.12},
		Pipedrive:             PipedriveSettings{DealTitleSuffix: "Cozystack"},
		WeeklyTargets:         WeeklyTargets{Touches: 60, Connections: 5, GuestInvites: 2, Offers: 3, Meetings: 1},
	}
}

// Normalized fills the zero values a hand-edited sales.yaml may leave.
func (s Settings) Normalized() Settings {
	d := DefaultSettings()
	if s.StaleDays <= 0 {
		s.StaleDays = d.StaleDays
	}
	if s.ConnectAfterTouches < 0 {
		s.ConnectAfterTouches = d.ConnectAfterTouches
	}
	if s.ConnectAfterReactions < 0 {
		s.ConnectAfterReactions = d.ConnectAfterReactions
	}
	if s.BatchSize < 0 {
		s.BatchSize = 0
	}
	if s.ResearchCycleDays <= 0 {
		s.ResearchCycleDays = d.ResearchCycleDays
	}
	if s.OfferWindowDays <= 0 {
		s.OfferWindowDays = d.OfferWindowDays
	}
	if s.EventLookaheadDays <= 0 {
		s.EventLookaheadDays = d.EventLookaheadDays
	}
	if strings.TrimSpace(s.ResearchRules) == "" {
		s.ResearchRules = d.ResearchRules
	}
	if s.Currency == "" {
		s.Currency = d.Currency
	}
	if s.Pipedrive.DealTitleSuffix == "" {
		s.Pipedrive.DealTitleSuffix = d.Pipedrive.DealTitleSuffix
	}
	return s
}

// Dataset is everything the sales repository holds.
type Dataset struct {
	Settings  Settings
	Companies []Company
	People    []Person
	Touches   []Touch
	Signals   []Signal
	Events    []Event
}
