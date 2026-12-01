package sales

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aenix-io/aeman/internal/sales/pipedrive"
	"github.com/aenix-io/aeman/pkg/gitstore"
	model "github.com/aenix-io/aeman/pkg/sales"
)

// Error is a refusal the caller can act on: an HTTP status, a stable code
// and a sentence.
type Error struct {
	Status int
	Code   string
	Detail string
}

func (e *Error) Error() string { return e.Detail }

func errf(status int, code, format string, a ...any) error {
	return &Error{Status: status, Code: code, Detail: fmt.Sprintf(format, a...)}
}

var (
	errNotConfigured = &Error{Status: http.StatusPreconditionFailed, Code: "pipedriveNotConfigured",
		Detail: "Pipedrive is not connected: set AEMAN_PIPEDRIVE_TOKEN and AEMAN_PIPEDRIVE_DOMAIN on the server"}
)

func notFound(kind, id string) error {
	return errf(http.StatusNotFound, kind+"NotFound", "no %s %q", kind, id)
}

func invalid(format string, a ...any) error {
	return errf(http.StatusBadRequest, "invalid", format, a...)
}

// Pipedrive is what the service needs of the Pipedrive client.
type Pipedrive interface {
	Configured() bool
	AppURL() string
	DealURL(id int64) string
	Pipelines(ctx context.Context) ([]model.PDPipeline, error)
	Stages(ctx context.Context) ([]model.PDStage, error)
	Deals(ctx context.Context) ([]model.PDDeal, error)
	FindOrCreateOrg(ctx context.Context, name string) (int64, error)
	CreatePerson(ctx context.Context, p pipedrive.NewPerson) (int64, error)
	CreateDeal(ctx context.Context, d pipedrive.NewDeal) (int64, error)
	AddNote(ctx context.Context, dealID, orgID int64, html string) error
}

// Service is the sales module's one set of actions, shared by REST and MCP.
type Service struct {
	store *Store
	pd    Pipedrive
	// Now is the clock; tests pin it.
	Now func() time.Time
	// Location is the zone "today" is read in.
	Location *time.Location

	// PipedriveReadOnly keeps Pipedrive to reading: the dashboard works, a
	// hand-over is refused — for a demo or staging server pointed at the
	// real account.
	PipedriveReadOnly bool

	reportMu  sync.Mutex
	report    *model.Report
	reportAt  time.Time
	reportTTL time.Duration
	pushMu    sync.Mutex
}

// NewService builds the service over a store and a Pipedrive client (nil:
// not connected).
func NewService(store *Store, pd Pipedrive) *Service {
	return &Service{store: store, pd: pd, Now: time.Now, Location: time.Local, reportTTL: 5 * time.Minute}
}

// Today is the day key the service is working on.
func (s *Service) Today() string { return s.Now().In(s.Location).Format("2006-01-02") }

func (s *Service) stamp() string { return s.Now().UTC().Format(time.RFC3339) }

func newID(now time.Time) string { return gitstore.NewID(now) }

// PipedriveInfo says whether Pipedrive is connected and where it lives.
func (s *Service) PipedriveInfo() (bool, string) {
	if s.pd == nil || !s.pd.Configured() {
		return false, ""
	}
	return true, s.pd.AppURL()
}

// Progress rebuilds the last weeks of a segment ("" for all).
func (s *Service) Progress(segment string, weeks int) (model.Progress, error) {
	if segment != "" && !model.Segment(segment).Valid() {
		return model.Progress{}, invalid("unknown segment %q", segment)
	}
	if weeks < 1 || weeks > 52 {
		weeks = 12
	}
	return model.BuildProgress(s.store.Data(), s.Today(), segment, weeks), nil
}

// View derives today's picture.
func (s *Service) View() model.View { return model.Derive(s.store.Data(), s.Today()) }

// ---- companies ----

// CompanyInput is a company's editable fields; nil leaves a field as it is
// and "" clears it.
type CompanyInput struct {
	Name     *string   `json:"name,omitempty"`
	Domain   *string   `json:"domain,omitempty"`
	LinkedIn *string   `json:"linkedin,omitempty"`
	Segment  *string   `json:"segment,omitempty" jsonschema:"dream100, integrator, foundation, industry, science or other"`
	Tier     *int      `json:"tier,omitempty" jsonschema:"1 (top) to 3; 0 clears"`
	Owner    *string   `json:"owner,omitempty"`
	Tags     *[]string `json:"tags,omitempty"`
	Notes    *string   `json:"notes,omitempty"`
	Parked   *bool     `json:"parked,omitempty"`
}

func (in CompanyInput) apply(c *model.Company) error {
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = strings.TrimSpace(*v)
		}
	}
	set(&c.Name, in.Name)
	if in.Domain != nil {
		c.Domain = model.NormalizeDomain(*in.Domain)
	}
	set(&c.LinkedIn, in.LinkedIn)
	if in.Segment != nil {
		c.Segment = model.Segment(*in.Segment)
	}
	if in.Tier != nil {
		c.Tier = *in.Tier
	}
	set(&c.Owner, in.Owner)
	if in.Tags != nil {
		c.Tags = *in.Tags
	}
	set(&c.Notes, in.Notes)
	if in.Parked != nil {
		c.Parked = *in.Parked
	}
	switch {
	case c.Name == "":
		return invalid("a company needs a name")
	case !c.Segment.Valid():
		return invalid("unknown segment %q (dream100, integrator, foundation, industry, science, other)", c.Segment)
	case c.Tier < 0 || c.Tier > 3:
		return invalid("tier is 1 to 3, or 0 for none")
	}
	return nil
}

func (s *Service) company(d model.Dataset, id string) (model.Company, error) {
	for _, c := range d.Companies {
		if c.ID == id {
			return c, nil
		}
	}
	return model.Company{}, notFound("company", id)
}

// CreateCompany adds a company; a domain already on record is refused.
func (s *Service) CreateCompany(actor string, in CompanyInput) (model.Company, error) {
	d := s.store.Data()
	c := model.Company{ID: newID(s.Now()), Segment: model.SegmentDream100, CreatedAt: s.stamp(), CreatedBy: actor}
	if err := in.apply(&c); err != nil {
		return c, err
	}
	for _, x := range d.Companies {
		if (c.Domain != "" && x.Domain == c.Domain) || model.NameKey(x.Name) == model.NameKey(c.Name) {
			return c, errf(http.StatusConflict, "duplicate", "%s is already on record", x.Name)
		}
	}
	return c, s.store.Apply(actor, "add company "+c.Name, Change{Companies: []model.Company{c}})
}

// UpdateCompany edits a company.
func (s *Service) UpdateCompany(actor, id string, in CompanyInput) (model.Company, error) {
	c, err := s.company(s.store.Data(), id)
	if err != nil {
		return c, err
	}
	if err := in.apply(&c); err != nil {
		return c, err
	}
	return c, s.store.Apply(actor, "edit company "+c.Name, Change{Companies: []model.Company{c}})
}

// DeleteCompany removes a company with its touches and signals; its people
// stay, with the company named as their employer.
func (s *Service) DeleteCompany(actor, id string) error {
	d := s.store.Data()
	c, err := s.company(d, id)
	if err != nil {
		return err
	}
	ch := Change{DeleteCompanies: []string{id}}
	for _, p := range d.People {
		if p.CompanyID == id {
			p.CompanyID, p.Employer = "", c.Name
			ch.People = append(ch.People, p)
		}
		for i := range p.History {
			if p.History[i].CompanyID == id {
				p.History[i].CompanyID = ""
				ch.People = append(ch.People, p)
			}
		}
	}
	for _, t := range d.Touches {
		if t.CompanyID == id {
			ch.DeleteTouches = append(ch.DeleteTouches, t.ID)
		}
	}
	for _, x := range d.Signals {
		if x.CompanyID == id {
			ch.DeleteSignals = append(ch.DeleteSignals, x.ID)
		}
	}
	return s.store.Apply(actor, "delete company "+c.Name, ch)
}

// Pass records today's pass over a company: the research (an agent's) or
// the manual check of its people.
func (s *Service) Pass(actor, id string, research, people bool, note string) (model.Company, error) {
	c, err := s.company(s.store.Data(), id)
	if err != nil {
		return c, err
	}
	if !research && !people {
		return c, invalid("say which pass: research or people")
	}
	today := s.Today()
	if research {
		c.ResearchedAt = today
		if note = strings.TrimSpace(note); note != "" {
			c.ResearchNote = note
		}
	}
	if people {
		c.PeopleCheckedAt = today
	}
	return c, s.store.Apply(actor, "pass over "+c.Name, Change{Companies: []model.Company{c}})
}

// ---- people ----

// PersonInput is a person's editable fields; nil leaves a field as it is.
type PersonInput struct {
	Name      *string `json:"name,omitempty"`
	Title     *string `json:"title,omitempty"`
	CompanyID *string `json:"company_id,omitempty" jsonschema:"a tracked company's id"`
	Employer  *string `json:"employer,omitempty" jsonschema:"an untracked current employer"`
	Role      *string `json:"role,omitempty" jsonschema:"champion, decision_maker, technical, influencer, user, other"`
	LinkedIn  *string `json:"linkedin,omitempty"`
	Email     *string `json:"email,omitempty"`
	Location  *string `json:"location,omitempty"`
	Owner     *string `json:"owner,omitempty"`
	Notes     *string `json:"notes,omitempty"`
}

func (in PersonInput) apply(p *model.Person, d model.Dataset) error {
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = strings.TrimSpace(*v)
		}
	}
	set(&p.Name, in.Name)
	set(&p.Title, in.Title)
	set(&p.CompanyID, in.CompanyID)
	set(&p.Employer, in.Employer)
	if in.Role != nil {
		p.Role = model.Role(*in.Role)
	}
	set(&p.LinkedIn, in.LinkedIn)
	set(&p.Email, in.Email)
	set(&p.Location, in.Location)
	set(&p.Owner, in.Owner)
	set(&p.Notes, in.Notes)
	if p.Name == "" {
		return invalid("a person needs a name")
	}
	if !p.Role.Valid() {
		return invalid("unknown role %q", p.Role)
	}
	if p.CompanyID != "" {
		found := false
		for _, c := range d.Companies {
			if c.ID == p.CompanyID {
				found = true
			}
		}
		if !found {
			return notFound("company", p.CompanyID)
		}
		p.Employer = ""
	}
	return nil
}

func (s *Service) person(d model.Dataset, id string) (model.Person, error) {
	for _, p := range d.People {
		if p.ID == id {
			return p, nil
		}
	}
	return model.Person{}, notFound("person", id)
}

// CreatePerson adds a person; one with a LinkedIn profile already on record
// is refused.
func (s *Service) CreatePerson(actor string, in PersonInput) (model.Person, error) {
	d := s.store.Data()
	p := model.Person{ID: newID(s.Now()), CreatedAt: s.stamp(), CreatedBy: actor}
	if err := in.apply(&p, d); err != nil {
		return p, err
	}
	if k := model.LinkedInKey(p.LinkedIn); k != "" {
		for _, x := range d.People {
			if model.LinkedInKey(x.LinkedIn) == k {
				return p, errf(http.StatusConflict, "duplicate", "%s is already on record", x.Name)
			}
		}
	}
	return p, s.store.Apply(actor, "add person "+p.Name, Change{People: []model.Person{p}})
}

// UpdatePerson edits a person. Changing the company here corrects a
// mistake; a person who left goes through MovePerson, which keeps history.
func (s *Service) UpdatePerson(actor, id string, in PersonInput) (model.Person, error) {
	d := s.store.Data()
	p, err := s.person(d, id)
	if err != nil {
		return p, err
	}
	if err := in.apply(&p, d); err != nil {
		return p, err
	}
	return p, s.store.Apply(actor, "edit person "+p.Name, Change{People: []model.Person{p}})
}

// DeletePerson removes a person and their touches; signals naming them keep
// the name as text.
func (s *Service) DeletePerson(actor, id string) error {
	d := s.store.Data()
	p, err := s.person(d, id)
	if err != nil {
		return err
	}
	ch := Change{DeletePeople: []string{id}}
	for _, t := range d.Touches {
		if t.PersonID == id {
			ch.DeleteTouches = append(ch.DeleteTouches, t.ID)
		}
	}
	for _, x := range d.Signals {
		if x.PersonID == id {
			x.PersonID, x.PersonName = "", p.Name
			ch.Signals = append(ch.Signals, x)
		}
	}
	return s.store.Apply(actor, "delete person "+p.Name, ch)
}

// MoveInput says where a person went.
type MoveInput struct {
	CompanyID string `json:"company_id,omitempty" jsonschema:"the tracked company they joined"`
	Employer  string `json:"employer,omitempty" jsonschema:"the untracked company they joined"`
	Title     string `json:"title,omitempty" jsonschema:"their new title"`
}

// MovePerson records that a person left their company: the old one goes to
// their history, and without a tracked new company they become alumni —
// still worked with, never dropped.
func (s *Service) MovePerson(actor, id string, in MoveInput) (model.Person, error) {
	d := s.store.Data()
	p, err := s.person(d, id)
	if err != nil {
		return p, err
	}
	if in.CompanyID != "" {
		if _, err := s.company(d, in.CompanyID); err != nil {
			return p, err
		}
		if in.CompanyID == p.CompanyID {
			return p, invalid("%s already works there", p.Name)
		}
	}
	left := model.Employment{CompanyID: p.CompanyID, CompanyName: p.Employer, Title: p.Title, Until: s.Today()}
	if p.CompanyID != "" {
		if c, err := s.company(d, p.CompanyID); err == nil {
			left.CompanyName = c.Name
		}
	}
	if left.CompanyName != "" {
		p.History = append(p.History, left)
	}
	p.CompanyID, p.Employer = in.CompanyID, strings.TrimSpace(in.Employer)
	if t := strings.TrimSpace(in.Title); t != "" {
		p.Title = t
	}
	p.Alumni = in.CompanyID == ""
	return p, s.store.Apply(actor, "move person "+p.Name, Change{People: []model.Person{p}})
}

// ---- touches ----

// TouchInput is one interaction to log.
type TouchInput struct {
	Kind      string `json:"kind" jsonschema:"comment_post, same_thread, comment_company_post, like, email, met, reacted, engaged, connect_sent, connect_accepted, message, offer, replied, meeting, commercial_reply, podcast_invite, podcast_accepted, podcast_recorded, media_invite, media_accepted, media_published"`
	PersonID  string `json:"person_id,omitempty"`
	CompanyID string `json:"company_id,omitempty" jsonschema:"needed only for a company-page touch with no person"`
	At        string `json:"at,omitempty" jsonschema:"YYYY-MM-DD; today when empty"`
	URL       string `json:"url,omitempty"`
	Note      string `json:"note,omitempty"`
}

// LogTouch records an interaction; the company is the person's own at the
// time, so the company's history keeps it after the person leaves.
func (s *Service) LogTouch(actor string, in TouchInput) (model.Touch, error) {
	d := s.store.Data()
	t := model.Touch{ID: newID(s.Now()), Kind: model.TouchKind(in.Kind), By: actor, URL: strings.TrimSpace(in.URL), Note: strings.TrimSpace(in.Note)}
	if !t.Kind.Valid() {
		return t, invalid("unknown touch kind %q", in.Kind)
	}
	t.At = s.Today()
	if in.At != "" {
		if _, ok := model.Day(in.At); !ok {
			return t, invalid("at is a day, YYYY-MM-DD")
		}
		t.At = in.At[:10]
	}
	label := ""
	switch {
	case in.PersonID != "":
		p, err := s.person(d, in.PersonID)
		if err != nil {
			return t, err
		}
		t.PersonID, t.CompanyID, label = p.ID, p.CompanyID, p.Name
	case in.CompanyID != "":
		c, err := s.company(d, in.CompanyID)
		if err != nil {
			return t, err
		}
		t.CompanyID, label = c.ID, c.Name
	default:
		return t, invalid("a touch names a person or a company")
	}
	return t, s.store.Apply(actor, fmt.Sprintf("%s: %s", label, t.Kind), Change{Touches: []model.Touch{t}})
}

// DeleteTouch undoes a touch logged by mistake.
func (s *Service) DeleteTouch(actor, id string) error {
	for _, t := range s.store.Data().Touches {
		if t.ID == id {
			return s.store.Apply(actor, "undo touch "+string(t.Kind), Change{DeleteTouches: []string{id}})
		}
	}
	return notFound("touch", id)
}

// ---- signals ----

// SignalInput is one signal to record.
type SignalInput struct {
	CompanyID  string `json:"company_id" jsonschema:"the company's id"`
	PersonID   string `json:"person_id,omitempty" jsonschema:"a tracked person this is about"`
	PersonName string `json:"person_name,omitempty" jsonschema:"a key person not tracked"`
	Category   string `json:"category" jsonschema:"news, funding, hiring, leadership, product, partnership, event, post, appearance, other"`
	Format     string `json:"format,omitempty" jsonschema:"for an appearance: talk, podcast, article, webinar, interview, video"`
	Venue      string `json:"venue,omitempty" jsonschema:"conference, podcast or publication"`
	Title      string `json:"title"`
	URL        string `json:"url,omitempty"`
	Summary    string `json:"summary,omitempty" jsonschema:"one sentence: why it matters for us"`
	Relevance  int    `json:"relevance,omitempty" jsonschema:"1 background, 2 worth a mention, 3 a reason to write today"`
	At         string `json:"at,omitempty" jsonschema:"YYYY-MM-DD the thing happened; today when empty"`
}

func (s *Service) signalFrom(d model.Dataset, actor, source string, in SignalInput) (model.Signal, error) {
	x := model.Signal{ID: newID(s.Now()), CompanyID: in.CompanyID, PersonID: in.PersonID, PersonName: strings.TrimSpace(in.PersonName),
		Category: model.SignalCategory(in.Category), Format: in.Format, Venue: strings.TrimSpace(in.Venue), Title: strings.TrimSpace(in.Title),
		URL: strings.TrimSpace(in.URL), Summary: strings.TrimSpace(in.Summary), Relevance: in.Relevance, Source: source, By: actor,
		CreatedAt: s.stamp(), At: s.Today()}
	if in.At != "" {
		if _, ok := model.Day(in.At); !ok {
			return x, invalid("at is a day, YYYY-MM-DD")
		}
		x.At = in.At[:10]
	}
	if _, err := s.company(d, x.CompanyID); err != nil {
		return x, err
	}
	if x.PersonID != "" {
		if _, err := s.person(d, x.PersonID); err != nil {
			return x, err
		}
	}
	switch {
	case x.Title == "":
		return x, invalid("a signal needs a title")
	case !x.Category.Valid():
		return x, invalid("unknown category %q", x.Category)
	case x.Relevance < 0 || x.Relevance > 3:
		return x, invalid("relevance is 1 to 3")
	}
	if x.Category == model.SignalAppearance && x.Format == "" {
		x.Format = "talk"
	}
	return x, nil
}

// duplicate reports a signal already on record: the same URL for the same
// company, or the same title on the same day when there is no URL.
func duplicate(have []model.Signal, x model.Signal) bool {
	for _, h := range have {
		if h.CompanyID != x.CompanyID {
			continue
		}
		if x.URL != "" && strings.EqualFold(strings.TrimRight(h.URL, "/"), strings.TrimRight(x.URL, "/")) {
			return true
		}
		if x.URL == "" && h.At == x.At && strings.EqualFold(h.Title, x.Title) {
			return true
		}
	}
	return false
}

// SignalResult says what happened to each signal of a batch.
type SignalResult struct {
	Added   []model.Signal `json:"added"`
	Skipped []string       `json:"skipped"` // "<title>: <why>"
}

// AddSignals records signals in one commit; duplicates and invalid ones are
// skipped with the reason, so an agent may re-run a batch.
func (s *Service) AddSignals(actor, source string, ins []SignalInput) (SignalResult, error) {
	d := s.store.Data()
	res := SignalResult{Added: []model.Signal{}, Skipped: []string{}}
	have := append([]model.Signal(nil), d.Signals...)
	for _, in := range ins {
		x, err := s.signalFrom(d, actor, source, in)
		if err != nil {
			res.Skipped = append(res.Skipped, fmt.Sprintf("%s: %v", in.Title, err))
			continue
		}
		if duplicate(have, x) {
			res.Skipped = append(res.Skipped, x.Title+": already on record")
			continue
		}
		have = append(have, x)
		res.Added = append(res.Added, x)
	}
	if len(res.Added) == 0 {
		return res, nil
	}
	return res, s.store.Apply(actor, fmt.Sprintf("record %d signal(s)", len(res.Added)), Change{Signals: res.Added})
}

// UpdateSignal replaces a signal's fields.
func (s *Service) UpdateSignal(actor, id string, in SignalInput) (model.Signal, error) {
	d := s.store.Data()
	for _, old := range d.Signals {
		if old.ID != id {
			continue
		}
		if in.CompanyID == "" {
			in.CompanyID = old.CompanyID
		}
		if in.At == "" {
			in.At = old.At
		}
		x, err := s.signalFrom(d, old.By, old.Source, in)
		if err != nil {
			return x, err
		}
		x.ID, x.CreatedAt = old.ID, old.CreatedAt
		// The file keeps its path even when the day moves to another month:
		// the month directory only spreads files out.
		return x, s.store.Apply(actor, "edit signal "+x.Title, Change{Signals: []model.Signal{x}})
	}
	return model.Signal{}, notFound("signal", id)
}

// DeleteSignal removes a signal.
func (s *Service) DeleteSignal(actor, id string) error {
	for _, x := range s.store.Data().Signals {
		if x.ID == id {
			return s.store.Apply(actor, "delete signal "+x.Title, Change{DeleteSignals: []string{id}})
		}
	}
	return notFound("signal", id)
}

// ---- events ----

// EventInput is an event of ours.
type EventInput struct {
	Name     string   `json:"name"`
	Date     string   `json:"date" jsonschema:"YYYY-MM-DD"`
	EndDate  string   `json:"end_date,omitempty"`
	Location string   `json:"location,omitempty"`
	URL      string   `json:"url,omitempty"`
	Topics   []string `json:"topics,omitempty"`
	Notes    string   `json:"notes,omitempty"`
}

func (in EventInput) apply(e *model.Event) error {
	e.Name, e.Date, e.EndDate = strings.TrimSpace(in.Name), strings.TrimSpace(in.Date), strings.TrimSpace(in.EndDate)
	e.Location, e.URL, e.Topics, e.Notes = strings.TrimSpace(in.Location), strings.TrimSpace(in.URL), in.Topics, strings.TrimSpace(in.Notes)
	if e.Name == "" {
		return invalid("an event needs a name")
	}
	if _, ok := model.Day(e.Date); !ok {
		return invalid("date is a day, YYYY-MM-DD")
	}
	return nil
}

// CreateEvent adds an event of ours.
func (s *Service) CreateEvent(actor string, in EventInput) (model.Event, error) {
	e := model.Event{ID: newID(s.Now()), CreatedAt: s.stamp()}
	if err := in.apply(&e); err != nil {
		return e, err
	}
	return e, s.store.Apply(actor, "add event "+e.Name, Change{Events: []model.Event{e}})
}

// UpdateEvent edits an event.
func (s *Service) UpdateEvent(actor, id string, in EventInput) (model.Event, error) {
	for _, e := range s.store.Data().Events {
		if e.ID == id {
			if err := in.apply(&e); err != nil {
				return e, err
			}
			return e, s.store.Apply(actor, "edit event "+e.Name, Change{Events: []model.Event{e}})
		}
	}
	return model.Event{}, notFound("event", id)
}

// DeleteEvent removes an event.
func (s *Service) DeleteEvent(actor, id string) error {
	for _, e := range s.store.Data().Events {
		if e.ID == id {
			return s.store.Apply(actor, "delete event "+e.Name, Change{DeleteEvents: []string{id}})
		}
	}
	return notFound("event", id)
}

// ---- settings ----

// UpdateSettings replaces the settings; zero values fall back to defaults.
func (s *Service) UpdateSettings(actor string, st model.Settings) (model.Settings, error) {
	old := s.store.Data().Settings
	st.Extra = old.Extra
	if st.FX == nil {
		st.FX = old.FX
	}
	st = st.Normalized()
	return st, s.store.Apply(actor, "edit settings", Change{Settings: &st})
}

// ---- import ----

// Import plans (and unless dryRun, writes) companies and people from Apollo.
func (s *Service) Import(actor, format string, companies []model.CompanyRecord, people []model.PersonRecord, segment string, tier int, dryRun bool) (model.ImportPlan, error) {
	seg := model.Segment(segment)
	if seg == "" {
		seg = model.SegmentDream100
	}
	if !seg.Valid() {
		return model.ImportPlan{}, invalid("unknown segment %q", segment)
	}
	if tier < 0 || tier > 3 {
		return model.ImportPlan{}, invalid("tier is 1 to 3, or 0 for none")
	}
	now := s.Now()
	plan := model.PlanImport(s.store.Data(), format, companies, people, model.ImportOptions{
		Segment: seg, Tier: tier, By: actor, Now: s.stamp(), NewID: func() string { return newID(now) },
	})
	if dryRun || (len(plan.Companies) == 0 && len(plan.People) == 0) {
		return plan, nil
	}
	return plan, s.store.Apply(actor, fmt.Sprintf("import %d companies and %d people", plan.Created.Companies, plan.Created.People),
		Change{Companies: plan.Companies, People: plan.People})
}

// ImportCSV is Import over an Apollo CSV export.
func (s *Service) ImportCSV(actor, csv, segment string, tier int, dryRun bool) (model.ImportPlan, error) {
	format, cs, ps, err := model.ParseCSV(csv)
	if err != nil {
		return model.ImportPlan{}, invalid("%v", err)
	}
	return s.Import(actor, format, cs, ps, segment, tier, dryRun)
}

// ---- Pipedrive ----

// PushResult is what the hand-over created.
type PushResult struct {
	OrgID   int64  `json:"org_id"`
	DealID  int64  `json:"deal_id"`
	DealURL string `json:"deal_url,omitempty"`
}

// Push hands a company to Pipedrive: the organisation, the chosen people and
// a deal with the history as a note — only after a commercial answer.
func (s *Service) Push(ctx context.Context, actor, companyID string, personIDs []string) (PushResult, error) {
	var res PushResult
	if s.pd == nil || !s.pd.Configured() {
		return res, errNotConfigured
	}
	if s.PipedriveReadOnly {
		return res, errf(http.StatusConflict, "pipedriveReadOnly", "Pipedrive is connected read-only on this server: nothing is created there")
	}
	s.pushMu.Lock()
	defer s.pushMu.Unlock()
	d := s.store.Data()
	v := model.Derive(d, s.Today())
	cv, ok, why := v.CanPush(companyID)
	if cv.ID == "" {
		return res, notFound("company", companyID)
	}
	if !ok {
		return res, errf(http.StatusConflict, "notReadyForPipedrive", "%s", why)
	}
	chosen := map[string]bool{}
	for _, id := range personIDs {
		chosen[id] = true
	}
	var people []model.PersonView
	for _, p := range v.People {
		if p.CompanyID == companyID && (chosen[p.ID] || (len(personIDs) == 0 && p.Stage.Rank() >= model.StageReplied.Rank())) {
			people = append(people, p)
		}
	}
	for id := range chosen {
		found := false
		for _, p := range people {
			found = found || p.ID == id
		}
		if !found {
			return res, invalid("person %q does not work at %s", id, cv.Name)
		}
	}
	// The furthest person first: they are the deal's contact.
	sort.SliceStable(people, func(i, j int) bool { return people[i].Stage.Rank() > people[j].Stage.Rank() })

	orgID, err := s.pd.FindOrCreateOrg(ctx, cv.Name)
	if err != nil {
		return res, pdErr(err)
	}
	var contact int64
	for _, p := range people {
		pid, err := s.pd.CreatePerson(ctx, pipedrive.NewPerson{Name: p.Name, Email: p.Email, OrgID: orgID})
		if err != nil {
			return res, pdErr(err)
		}
		if contact == 0 {
			contact = pid
		}
	}
	st := d.Settings.Normalized()
	dealID, err := s.pd.CreateDeal(ctx, pipedrive.NewDeal{Title: cv.Name + " — " + st.Pipedrive.DealTitleSuffix, OrgID: orgID, PersonID: contact,
		PipelineID: st.Pipedrive.PipelineID, StageID: st.Pipedrive.StageID})
	if err != nil {
		return res, pdErr(err)
	}
	if err := s.pd.AddNote(ctx, dealID, orgID, historyNote(cv, people, d)); err != nil {
		return res, pdErr(err)
	}
	c, _ := s.company(s.store.Data(), companyID)
	c.Pipedrive = &model.PipedriveLink{OrgID: orgID, DealID: dealID, PushedAt: s.stamp(), PushedBy: actor}
	if err := s.store.Apply(actor, "push "+c.Name+" to Pipedrive", Change{Companies: []model.Company{c}}); err != nil {
		return res, err
	}
	s.reportMu.Lock()
	s.report = nil
	s.reportMu.Unlock()
	return PushResult{OrgID: orgID, DealID: dealID, DealURL: s.pd.DealURL(dealID)}, nil
}

func pdErr(err error) error {
	return errf(http.StatusBadGateway, "pipedriveFailed", "Pipedrive: %v", err)
}

// historyNote is the note a pushed deal carries: who we talked to, every
// touch and signal, newest first.
func historyNote(c model.CompanyView, people []model.PersonView, d model.Dataset) string {
	var b strings.Builder
	esc := html.EscapeString
	names := map[string]string{}
	for _, p := range d.People {
		names[p.ID] = p.Name
	}
	fmt.Fprintf(&b, "<p><b>From aeman sales</b> — %s</p>", esc(c.Name))
	if len(people) > 0 {
		b.WriteString("<p><b>People</b></p><ul>")
		for _, p := range people {
			fmt.Fprintf(&b, "<li>%s, %s — %s</li>", esc(p.Name), esc(p.Title), esc(string(p.Stage)))
		}
		b.WriteString("</ul>")
	}
	var touches []model.Touch
	for _, t := range d.Touches {
		if t.CompanyID == c.ID {
			touches = append(touches, t)
		}
	}
	sort.SliceStable(touches, func(i, j int) bool { return touches[i].At > touches[j].At })
	if len(touches) > 0 {
		b.WriteString("<p><b>Touches</b></p><ul>")
		for _, t := range touches {
			fmt.Fprintf(&b, "<li>%s — %s %s by %s", esc(t.At), esc(names[t.PersonID]), esc(string(t.Kind)), esc(t.By))
			if t.Note != "" {
				fmt.Fprintf(&b, ": %s", esc(t.Note))
			}
			b.WriteString("</li>")
		}
		b.WriteString("</ul>")
	}
	var sigs []model.Signal
	for _, x := range d.Signals {
		if x.CompanyID == c.ID {
			sigs = append(sigs, x)
		}
	}
	sort.SliceStable(sigs, func(i, j int) bool { return sigs[i].At > sigs[j].At })
	if len(sigs) > 0 {
		b.WriteString("<p><b>Signals</b></p><ul>")
		for _, x := range sigs {
			title := esc(x.Title)
			if x.URL != "" {
				title = fmt.Sprintf(`<a href="%s">%s</a>`, esc(x.URL), title)
			}
			fmt.Fprintf(&b, "<li>%s — %s: %s", esc(x.At), esc(string(x.Category)), title)
			if x.Summary != "" {
				fmt.Fprintf(&b, " — %s", esc(x.Summary))
			}
			b.WriteString("</li>")
		}
		b.WriteString("</ul>")
	}
	return b.String()
}

// Report reads Pipedrive and derives the pipeline report, cached.
func (s *Service) Report(ctx context.Context, refresh bool) (model.Report, error) {
	if s.pd == nil || !s.pd.Configured() {
		return model.Report{}, errNotConfigured
	}
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	if !refresh && s.report != nil && s.Now().Sub(s.reportAt) < s.reportTTL {
		return *s.report, nil
	}
	pipelines, err := s.pd.Pipelines(ctx)
	if err != nil {
		return model.Report{}, pdErr(err)
	}
	stages, err := s.pd.Stages(ctx)
	if err != nil {
		return model.Report{}, pdErr(err)
	}
	deals, err := s.pd.Deals(ctx)
	if err != nil {
		return model.Report{}, pdErr(err)
	}
	d := s.store.Data()
	from := map[int64]string{}
	for _, c := range d.Companies {
		if c.Pipedrive != nil && c.Pipedrive.DealID != 0 {
			from[c.Pipedrive.DealID] = c.ID
		}
	}
	r := model.BuildReport(pipelines, stages, deals, d.Settings.Normalized(), s.Now().UTC(), from, s.pd.DealURL)
	s.report, s.reportAt = &r, s.Now()
	return r, nil
}

// asError unwraps a refusal of this package.
func asError(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}
