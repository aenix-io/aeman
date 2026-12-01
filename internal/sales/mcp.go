package sales

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	model "github.com/aenix-io/aeman/pkg/sales"
)

// Who resolves an MCP caller's visitor from the call's context.
type Who func(ctx context.Context) (Visitor, error)

// AddTools adds the sales tools to an MCP server. Every call is checked
// against the caller's rights on the sales repository.
func AddTools(s *mcp.Server, svc *Service, who Who) {
	t := &tools{svc: svc, who: who}
	mcp.AddTool(s, &mcp.Tool{Name: "sales_today", Description: "The sales module's work for today: the batch of companies due for their weekly pass (with each company's people and stages), the people ready for a LinkedIn connection request, the people with a reason to receive an offer (and the reasons), and the people who have gone quiet. Start here when asked what to do in sales today."}, t.today)
	mcp.AddTool(s, &mcp.Tool{Name: "sales_research_batch", Description: "The companies due for research today, each with its domain, LinkedIn, people (name, title, LinkedIn), the URLs already on record (skip those) and recent signal titles, plus the research rules to follow. To process the batch: research each company and its key people on the web within the rules, record findings with sales_add_signals (a talk, podcast, article or interview is category appearance with format and venue, attached to person_id when the person is tracked, else person_name), then close every company with sales_mark_researched — also when nothing new was found."}, t.researchBatch)
	mcp.AddTool(s, &mcp.Tool{Name: "sales_add_signals", Description: "Record market signals and public appearances in bulk. Duplicates (same URL for the same company) are skipped and reported, so a batch can be re-run safely. Each signal needs company_id, category, title and preferably url, a one-sentence summary of why it matters, relevance 1–3 and the day it happened (at)."}, t.addSignals)
	mcp.AddTool(s, &mcp.Tool{Name: "sales_mark_researched", Description: "Close today's research pass for companies, each with a one-line note of what was found (or that nothing was)."}, t.markResearched)
	mcp.AddTool(s, &mcp.Tool{Name: "sales_find", Description: "Find companies and people by name, domain, title or LinkedIn URL (case-insensitive substring). Returns ids for the other tools."}, t.find)
	mcp.AddTool(s, &mcp.Tool{Name: "sales_dossier", Description: "Everything about one company (company_id) or one person (person_id): derived stage, next step, offer reasons, people, and the whole timeline of touches and signals."}, t.dossier)
	mcp.AddTool(s, &mcp.Tool{Name: "sales_import", Description: "Import companies and people — e.g. what the Apollo tools returned. Matches what is on record by Apollo id, domain, LinkedIn, email and name, only fills empty fields, never moves a person (a changed employer is reported instead). Use dry_run first to show the user what will happen."}, t.importRecords)
	mcp.AddTool(s, &mcp.Tool{Name: "sales_log_touch", Description: "Log one interaction the user describes: what we did (comment_post, same_thread, comment_company_post, like, email, met, connect_sent, message, offer, podcast_invite, media_invite) or what they did (reacted, engaged, connect_accepted, replied, meeting, commercial_reply, podcast_accepted, media_accepted), or both (podcast_recorded, media_published — the guest track of our podcast and our media). Find the person with sales_find first. LinkedIn actions are done by the user by hand; this only records them."}, t.logTouch)
	mcp.AddTool(s, &mcp.Tool{Name: "sales_update_person", Description: "Edit a person's fields, or record that they left their company (moved): to a tracked company (company_id) or an untracked one (employer). A person who left without joining a tracked company becomes alumni and stays in the work."}, t.updatePerson)
	mcp.AddTool(s, &mcp.Tool{Name: "sales_add_event", Description: "Add an event of ours (webinar, conference, meetup). An upcoming event gives connected people a reason to hear from us."}, t.addEvent)
	mcp.AddTool(s, &mcp.Tool{Name: "sales_progress", Description: "How the outreach moves, week by week (12 weeks by default), for one segment (dream100, integrator, foundation, industry, science, other) or all: people and companies by stage as each week ended, the week's activity (touches, reactions, connections, guest invitations, offers, meetings, hand-overs), who moved up this week, and this week's pace against the weekly targets."}, t.progress)
	mcp.AddTool(s, &mcp.Tool{Name: "sales_pipeline", Description: "The Pipedrive pipeline report: open and weighted pipeline, new pipeline, won and lost (churn), win rate, forecast by close month, stages, deals moved this week, overdue deals and deals that came from the sales module."}, t.pipeline)
	mcp.AddTool(s, &mcp.Tool{Name: "sales_push_to_pipedrive", Description: "Hand a company over to Pipedrive: organisation, the chosen people and a deal with the history as a note. Refused until a person there has answered commercially (booked a meeting or asked for a proposal). Confirm with the user before calling."}, t.push)
}

type tools struct {
	svc *Service
	who Who
}

func (t *tools) visitor(ctx context.Context, write bool) (Visitor, error) {
	v, err := t.who(ctx)
	switch {
	case err != nil:
		return v, err
	case !v.CanRead:
		return v, errors.New("this account cannot read the sales repository")
	case write && !v.CanWrite:
		return v, errors.New("this account cannot write to the sales repository")
	}
	return v, nil
}

type empty struct{}

// brief is a person in a list.
type brief struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Title     string   `json:"title,omitempty"`
	Company   string   `json:"company,omitempty"`
	LinkedIn  string   `json:"linkedin,omitempty"`
	Stage     string   `json:"stage"`
	QuietDays *int     `json:"quiet_days,omitempty"`
	NextStep  string   `json:"next_step,omitempty"`
	Reasons   []string `json:"reasons,omitempty"`
}

func companyNames(v model.View) map[string]string {
	m := map[string]string{}
	for _, c := range v.Companies {
		m[c.ID] = c.Name
	}
	return m
}

func briefOf(p model.PersonView, names map[string]string) brief {
	co := names[p.CompanyID]
	if co == "" {
		co = p.Employer
	}
	return brief{ID: p.ID, Name: p.Name, Title: p.Title, Company: co, LinkedIn: p.LinkedIn, Stage: string(p.Stage),
		QuietDays: p.QuietDays, NextStep: p.NextStep, Reasons: p.OfferReasons}
}

func (t *tools) today(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, any, error) {
	if _, err := t.visitor(ctx, false); err != nil {
		return nil, nil, err
	}
	v := t.svc.View()
	names := companyNames(v)
	people := map[string]model.PersonView{}
	for _, p := range v.People {
		people[p.ID] = p
	}
	type batchCo struct {
		ID           string  `json:"id"`
		Name         string  `json:"name"`
		Stage        string  `json:"stage"`
		ResearchedAt string  `json:"researched_at,omitempty"`
		PeopleAt     string  `json:"people_checked_at,omitempty"`
		People       []brief `json:"people"`
	}
	out := struct {
		Date     string    `json:"date"`
		Batch    []batchCo `json:"batch"`
		DueTotal int       `json:"due_total"`
		Ready    []brief   `json:"ready_to_connect"`
		Offers   []brief   `json:"reasons_to_write"`
		Quiet    []brief   `json:"gone_quiet"`
	}{Date: v.Today.Date, DueTotal: v.Today.DueTotal, Batch: []batchCo{}, Ready: []brief{}, Offers: []brief{}, Quiet: []brief{}}
	for _, id := range v.Today.Batch {
		for _, c := range v.Companies {
			if c.ID != id {
				continue
			}
			b := batchCo{ID: c.ID, Name: c.Name, Stage: string(c.Stage), ResearchedAt: c.ResearchedAt, PeopleAt: c.PeopleCheckedAt, People: []brief{}}
			for _, p := range v.People {
				if p.CompanyID == c.ID {
					b.People = append(b.People, briefOf(p, names))
				}
			}
			out.Batch = append(out.Batch, b)
		}
	}
	for _, id := range v.Today.Ready {
		out.Ready = append(out.Ready, briefOf(people[id], names))
	}
	for _, o := range v.Today.Offers {
		out.Offers = append(out.Offers, briefOf(people[o.PersonID], names))
	}
	for i, id := range v.Today.Quiet {
		if i == 30 {
			break
		}
		out.Quiet = append(out.Quiet, briefOf(people[id], names))
	}
	return nil, out, nil
}

type researchIn struct {
	Limit int `json:"limit,omitempty" jsonschema:"at most this many companies; the whole remaining batch when 0"`
}

func (t *tools) researchBatch(ctx context.Context, _ *mcp.CallToolRequest, in researchIn) (*mcp.CallToolResult, any, error) {
	if _, err := t.visitor(ctx, false); err != nil {
		return nil, nil, err
	}
	v := t.svc.View()
	type co struct {
		ID           string   `json:"id"`
		Name         string   `json:"name"`
		Domain       string   `json:"domain,omitempty"`
		LinkedIn     string   `json:"linkedin,omitempty"`
		Segment      string   `json:"segment"`
		Notes        string   `json:"notes,omitempty"`
		LastResearch string   `json:"last_research,omitempty"`
		People       []brief  `json:"people"`
		KnownURLs    []string `json:"known_urls"`
		Recent       []string `json:"recent_signals"`
	}
	out := struct {
		Date      string `json:"date"`
		Rules     string `json:"rules"`
		Companies []co   `json:"companies"`
		Remaining int    `json:"remaining"`
	}{Date: v.Today.Date, Rules: v.Settings.ResearchRules, Companies: []co{}}
	names := companyNames(v)
	for _, id := range v.Today.Batch {
		for _, c := range v.Companies {
			if c.ID != id || c.ResearchedAt == v.Today.Date {
				continue
			}
			out.Remaining++
			if in.Limit > 0 && len(out.Companies) >= in.Limit {
				continue
			}
			x := co{ID: c.ID, Name: c.Name, Domain: c.Domain, LinkedIn: c.LinkedIn, Segment: string(c.Segment), Notes: c.Notes,
				LastResearch: c.ResearchedAt, People: []brief{}, KnownURLs: []string{}, Recent: []string{}}
			for _, p := range v.People {
				if p.CompanyID == c.ID {
					x.People = append(x.People, brief{ID: p.ID, Name: p.Name, Title: p.Title, LinkedIn: p.LinkedIn, Stage: string(p.Stage), Company: names[c.ID]})
				}
			}
			sigs := []model.Signal{}
			for _, s := range v.Signals {
				if s.CompanyID == c.ID {
					sigs = append(sigs, s)
					if s.URL != "" {
						x.KnownURLs = append(x.KnownURLs, s.URL)
					}
				}
			}
			sort.Slice(sigs, func(i, j int) bool { return sigs[i].At > sigs[j].At })
			for i, s := range sigs {
				if i == 10 {
					break
				}
				x.Recent = append(x.Recent, s.At+" "+s.Title)
			}
			out.Companies = append(out.Companies, x)
		}
	}
	return nil, out, nil
}

type addSignalsIn struct {
	Signals []SignalInput `json:"signals"`
}

func (t *tools) addSignals(ctx context.Context, _ *mcp.CallToolRequest, in addSignalsIn) (*mcp.CallToolResult, any, error) {
	v, err := t.visitor(ctx, true)
	if err != nil {
		return nil, nil, err
	}
	res, err := t.svc.AddSignals(v.Login, "agent", in.Signals)
	if err != nil {
		return nil, nil, err
	}
	return nil, struct {
		Added   int      `json:"added"`
		Skipped []string `json:"skipped"`
	}{len(res.Added), res.Skipped}, nil
}

type markIn struct {
	Companies []struct {
		CompanyID string `json:"company_id"`
		Note      string `json:"note,omitempty" jsonschema:"one line: what was found, or that nothing new was"`
	} `json:"companies"`
}

func (t *tools) markResearched(ctx context.Context, _ *mcp.CallToolRequest, in markIn) (*mcp.CallToolResult, any, error) {
	v, err := t.visitor(ctx, true)
	if err != nil {
		return nil, nil, err
	}
	done, failed := []string{}, []string{}
	for _, c := range in.Companies {
		co, err := t.svc.Pass(v.Login, c.CompanyID, true, false, c.Note)
		if err != nil {
			failed = append(failed, c.CompanyID+": "+err.Error())
			continue
		}
		done = append(done, co.Name)
	}
	return nil, struct {
		Done   []string `json:"done"`
		Failed []string `json:"failed"`
	}{done, failed}, nil
}

type findIn struct {
	Query string `json:"query"`
}

func (t *tools) find(ctx context.Context, _ *mcp.CallToolRequest, in findIn) (*mcp.CallToolResult, any, error) {
	if _, err := t.visitor(ctx, false); err != nil {
		return nil, nil, err
	}
	q := strings.ToLower(strings.TrimSpace(in.Query))
	if q == "" {
		return nil, nil, errors.New("query is empty")
	}
	match := func(xs ...string) bool {
		for _, x := range xs {
			if x != "" && strings.Contains(strings.ToLower(x), q) {
				return true
			}
		}
		return false
	}
	v := t.svc.View()
	names := companyNames(v)
	type coHit struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Domain  string `json:"domain,omitempty"`
		Segment string `json:"segment"`
		Stage   string `json:"stage"`
	}
	out := struct {
		Companies []coHit `json:"companies"`
		People    []brief `json:"people"`
	}{Companies: []coHit{}, People: []brief{}}
	for _, c := range v.Companies {
		if match(c.Name, c.Domain, c.LinkedIn) {
			out.Companies = append(out.Companies, coHit{c.ID, c.Name, c.Domain, string(c.Segment), string(c.Stage)})
		}
	}
	for _, p := range v.People {
		if match(p.Name, p.Title, p.LinkedIn, p.Email, p.Employer) {
			out.People = append(out.People, briefOf(p, names))
		}
	}
	return nil, out, nil
}

type dossierIn struct {
	CompanyID string `json:"company_id,omitempty"`
	PersonID  string `json:"person_id,omitempty"`
}

func (t *tools) dossier(ctx context.Context, _ *mcp.CallToolRequest, in dossierIn) (*mcp.CallToolResult, any, error) {
	if _, err := t.visitor(ctx, false); err != nil {
		return nil, nil, err
	}
	v := t.svc.View()
	names := companyNames(v)
	var touches []model.Touch
	var signals []model.Signal
	switch {
	case in.PersonID != "":
		for _, p := range v.People {
			if p.ID != in.PersonID {
				continue
			}
			for _, x := range v.Touches {
				if x.PersonID == p.ID {
					touches = append(touches, x)
				}
			}
			for _, x := range v.Signals {
				if x.PersonID == p.ID {
					signals = append(signals, x)
				}
			}
			return nil, struct {
				Person  model.PersonView `json:"person"`
				Company string           `json:"company,omitempty"`
				Touches []model.Touch    `json:"touches"`
				Signals []model.Signal   `json:"signals"`
			}{p, names[p.CompanyID], newestTouches(touches), newestSignals(signals)}, nil
		}
		return nil, nil, notFound("person", in.PersonID)
	case in.CompanyID != "":
		for _, c := range v.Companies {
			if c.ID != in.CompanyID {
				continue
			}
			people := []brief{}
			for _, p := range v.People {
				if p.CompanyID == c.ID {
					people = append(people, briefOf(p, names))
				}
			}
			for _, x := range v.Touches {
				if x.CompanyID == c.ID {
					touches = append(touches, x)
				}
			}
			for _, x := range v.Signals {
				if x.CompanyID == c.ID {
					signals = append(signals, x)
				}
			}
			return nil, struct {
				Company model.CompanyView `json:"company"`
				People  []brief           `json:"people"`
				Touches []model.Touch     `json:"touches"`
				Signals []model.Signal    `json:"signals"`
			}{c, people, newestTouches(touches), newestSignals(signals)}, nil
		}
		return nil, nil, notFound("company", in.CompanyID)
	}
	return nil, nil, errors.New("give company_id or person_id")
}

func newestTouches(xs []model.Touch) []model.Touch {
	out := append([]model.Touch{}, xs...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].At > out[j].At })
	return out
}

func newestSignals(xs []model.Signal) []model.Signal {
	out := append([]model.Signal{}, xs...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].At > out[j].At })
	return out
}

type importIn struct {
	Companies []model.CompanyRecord `json:"companies,omitempty"`
	People    []model.PersonRecord  `json:"people,omitempty"`
	Segment   string                `json:"segment" jsonschema:"dream100, integrator, foundation, industry, science or other — for companies created by this import"`
	Tier      int                   `json:"tier,omitempty"`
	DryRun    bool                  `json:"dry_run,omitempty"`
}

func (t *tools) importRecords(ctx context.Context, _ *mcp.CallToolRequest, in importIn) (*mcp.CallToolResult, any, error) {
	v, err := t.visitor(ctx, !in.DryRun)
	if err != nil {
		return nil, nil, err
	}
	format := "people"
	if len(in.People) == 0 {
		format = "companies"
	}
	plan, err := t.svc.Import(v.Login, format, in.Companies, in.People, in.Segment, in.Tier, in.DryRun)
	if err != nil {
		return nil, nil, err
	}
	return nil, plan, nil
}

func (t *tools) logTouch(ctx context.Context, _ *mcp.CallToolRequest, in TouchInput) (*mcp.CallToolResult, any, error) {
	v, err := t.visitor(ctx, true)
	if err != nil {
		return nil, nil, err
	}
	x, err := t.svc.LogTouch(v.Login, in)
	if err != nil {
		return nil, nil, err
	}
	return nil, x, nil
}

type updatePersonIn struct {
	PersonID string      `json:"person_id"`
	Update   PersonInput `json:"update,omitempty"`
	Moved    *MoveInput  `json:"moved,omitempty" jsonschema:"set when the person left their company"`
}

func (t *tools) updatePerson(ctx context.Context, _ *mcp.CallToolRequest, in updatePersonIn) (*mcp.CallToolResult, any, error) {
	v, err := t.visitor(ctx, true)
	if err != nil {
		return nil, nil, err
	}
	var p model.Person
	if in.Moved != nil {
		if p, err = t.svc.MovePerson(v.Login, in.PersonID, *in.Moved); err != nil {
			return nil, nil, err
		}
	}
	if in.Update != (PersonInput{}) {
		if p, err = t.svc.UpdatePerson(v.Login, in.PersonID, in.Update); err != nil {
			return nil, nil, err
		}
	}
	if p.ID == "" {
		return nil, nil, errors.New("nothing to change: give update or moved")
	}
	return nil, p, nil
}

func (t *tools) addEvent(ctx context.Context, _ *mcp.CallToolRequest, in EventInput) (*mcp.CallToolResult, any, error) {
	v, err := t.visitor(ctx, true)
	if err != nil {
		return nil, nil, err
	}
	e, err := t.svc.CreateEvent(v.Login, in)
	if err != nil {
		return nil, nil, err
	}
	return nil, e, nil
}

func (t *tools) pipeline(ctx context.Context, _ *mcp.CallToolRequest, _ empty) (*mcp.CallToolResult, any, error) {
	if _, err := t.visitor(ctx, false); err != nil {
		return nil, nil, err
	}
	r, err := t.svc.Report(ctx, false)
	if err != nil {
		return nil, nil, err
	}
	return nil, r, nil
}

type pushIn struct {
	CompanyID string   `json:"company_id"`
	PersonIDs []string `json:"person_ids,omitempty" jsonschema:"the people to create in Pipedrive; default: those who replied or answered commercially"`
}

func (t *tools) push(ctx context.Context, _ *mcp.CallToolRequest, in pushIn) (*mcp.CallToolResult, any, error) {
	v, err := t.visitor(ctx, true)
	if err != nil {
		return nil, nil, err
	}
	res, err := t.svc.Push(ctx, v.Login, in.CompanyID, in.PersonIDs)
	if err != nil {
		return nil, nil, err
	}
	return nil, res, nil
}

type progressIn struct {
	Segment string `json:"segment,omitempty" jsonschema:"dream100, integrator, foundation, industry, science or other; all segments when empty"`
	Weeks   int    `json:"weeks,omitempty" jsonschema:"how many weeks back, 12 by default"`
}

func (t *tools) progress(ctx context.Context, _ *mcp.CallToolRequest, in progressIn) (*mcp.CallToolResult, any, error) {
	if _, err := t.visitor(ctx, false); err != nil {
		return nil, nil, err
	}
	p, err := t.svc.Progress(in.Segment, in.Weeks)
	if err != nil {
		return nil, nil, err
	}
	return nil, p, nil
}
