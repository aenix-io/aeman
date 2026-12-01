// Package pipedrive is the sales module's client for Pipedrive's v1 REST API:
// it reads pipelines, stages and deals for the pipeline report and creates
// the organisation, people, deal and note of a push. Authentication is an
// API token sent as the api_token query parameter, which is why every error
// this package returns is scrubbed of it: a transport error embeds the full
// request URL, and errors end up in logs and API responses.
package pipedrive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aenix-io/aeman/pkg/sales"
)

// DefaultBaseURL is Pipedrive's v1 API.
const DefaultBaseURL = "https://api.pipedrive.com/v1"

// pageSize is the largest page Pipedrive serves for deals.
const pageSize = 500

// Client talks to one Pipedrive company account.
type Client struct {
	BaseURL string
	Token   string
	// Domain is the company subdomain (<domain>.pipedrive.com), used only for
	// links back into the app.
	Domain string
	HTTP   *http.Client
}

// New is a client for the token's account; the HTTP client times out after
// 30 seconds so a hung Pipedrive cannot hold a request forever even when the
// caller's context has no deadline.
func New(token, domain string) *Client {
	return &Client{
		BaseURL: DefaultBaseURL,
		Token:   token,
		Domain:  domain,
		HTTP:    &http.Client{Timeout: 30 * time.Second},
	}
}

// Configured reports whether there is a token to call Pipedrive with.
func (c *Client) Configured() bool { return c != nil && c.Token != "" }

// AppURL is the company's Pipedrive app, "" without a domain.
func (c *Client) AppURL() string {
	if c == nil || c.Domain == "" {
		return ""
	}
	return "https://" + c.Domain + ".pipedrive.com"
}

// DealURL links a deal in the app, "" without a domain.
func (c *Client) DealURL(id int64) string {
	if app := c.AppURL(); app != "" {
		return app + "/deal/" + strconv.FormatInt(id, 10)
	}
	return ""
}

// NewPerson is a person to create.
type NewPerson struct {
	Name  string
	Email string
	OrgID int64
}

// NewDeal is a deal to create; a zero pipeline or stage leaves the choice to
// Pipedrive's defaults.
type NewDeal struct {
	Title      string
	OrgID      int64
	PersonID   int64
	PipelineID int64
	StageID    int64
}

// Error is a failed call. Its text never holds the token; Unwrap gives the
// underlying cause (context.DeadlineExceeded, say) with the URL stripped.
type Error struct {
	Method, Path string
	Status       int // 0 when no response came back
	Message      string
	cause        error
}

func (e *Error) Error() string {
	s := "pipedrive: " + e.Method + " " + e.Path + ": "
	if e.Status != 0 {
		s += strconv.Itoa(e.Status) + ": "
	}
	return s + e.Message
}

func (e *Error) Unwrap() error { return e.cause }

// envelope is Pipedrive's response wrapper.
type envelope struct {
	Success        bool            `json:"success"`
	Data           json.RawMessage `json:"data"`
	Error          string          `json:"error"`
	AdditionalData struct {
		Pagination struct {
			More      bool  `json:"more_items_in_collection"`
			NextStart int64 `json:"next_start"`
		} `json:"pagination"`
	} `json:"additional_data"`
}

// redact removes the token from a text that may quote the request URL.
func (c *Client) redact(s string) string {
	if c.Token == "" {
		return s
	}
	s = strings.ReplaceAll(s, c.Token, "REDACTED")
	// The URL-escaped form too, should a token ever need escaping.
	if esc := url.QueryEscape(c.Token); esc != c.Token {
		s = strings.ReplaceAll(s, esc, "REDACTED")
	}
	return s
}

// do calls method path with query and an optional JSON body and returns the
// envelope of a successful answer.
func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any) (*envelope, error) {
	fail := func(status int, msg string, cause error) error {
		// A *url.Error quotes the full URL; keep only what it wraps.
		var ue *url.Error
		if errors.As(cause, &ue) {
			cause = ue.Err
		}
		if cause != nil && strings.Contains(cause.Error(), c.Token) && c.Token != "" {
			cause = errors.New(c.redact(cause.Error()))
		}
		return &Error{Method: method, Path: path, Status: status, Message: c.redact(msg), cause: cause}
	}

	q := url.Values{}
	for k, v := range query {
		q[k] = v
	}
	q.Set("api_token", c.Token)
	u := strings.TrimRight(c.BaseURL, "/") + path + "?" + q.Encode()

	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, fail(0, err.Error(), err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, fail(0, err.Error(), err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fail(0, err.Error(), err)
	}
	defer func() { _ = resp.Body.Close() }()
	// Pipedrive's pages are small; the cap guards against a runaway body.
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, fail(resp.StatusCode, "reading the response: "+err.Error(), err)
	}
	var env envelope
	jsonErr := json.Unmarshal(raw, &env)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		msg := http.StatusText(resp.StatusCode)
		if jsonErr == nil && env.Error != "" {
			msg = env.Error
		}
		return nil, fail(resp.StatusCode, msg, nil)
	}
	if jsonErr != nil {
		return nil, fail(0, "decoding the response: "+jsonErr.Error(), jsonErr)
	}
	if !env.Success {
		msg := env.Error
		if msg == "" {
			msg = "the call did not succeed"
		}
		return nil, fail(0, msg, nil)
	}
	return &env, nil
}

// decode reads an envelope's data into v; null data leaves v untouched.
func (c *Client) decode(method, path string, env *envelope, v any) error {
	if len(env.Data) == 0 || string(env.Data) == "null" {
		return nil
	}
	if err := json.Unmarshal(env.Data, v); err != nil {
		return &Error{Method: method, Path: path, Message: "decoding the data: " + c.redact(err.Error()), cause: err}
	}
	return nil
}

// Pipelines lists every pipeline.
func (c *Client) Pipelines(ctx context.Context) ([]sales.PDPipeline, error) {
	env, err := c.do(ctx, http.MethodGet, "/pipelines", nil, nil)
	if err != nil {
		return nil, err
	}
	out := []sales.PDPipeline{}
	return out, c.decode(http.MethodGet, "/pipelines", env, &out)
}

// Stages lists every stage of every pipeline.
func (c *Client) Stages(ctx context.Context) ([]sales.PDStage, error) {
	env, err := c.do(ctx, http.MethodGet, "/stages", nil, nil)
	if err != nil {
		return nil, err
	}
	out := []sales.PDStage{}
	return out, c.decode(http.MethodGet, "/stages", env, &out)
}

// wireDeal is a deal as Pipedrive sends it: org_id is an object or null and
// the optional strings may be null, which PDDeal's flat fields cannot take.
type wireDeal struct {
	ID                int64    `json:"id"`
	Title             string   `json:"title"`
	Value             float64  `json:"value"`
	Currency          string   `json:"currency"`
	Status            string   `json:"status"`
	PipelineID        int64    `json:"pipeline_id"`
	StageID           int64    `json:"stage_id"`
	Probability       *float64 `json:"probability"`
	AddTime           *string  `json:"add_time"`
	StageChangeTime   *string  `json:"stage_change_time"`
	WonTime           *string  `json:"won_time"`
	LostTime          *string  `json:"lost_time"`
	ExpectedCloseDate *string  `json:"expected_close_date"`
	LostReason        *string  `json:"lost_reason"`
	OrgID             *struct {
		Name  string `json:"name"`
		Value int64  `json:"value"`
	} `json:"org_id"`
	OrgName   *string `json:"org_name"`
	OwnerName *string `json:"owner_name"`
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (w wireDeal) deal() sales.PDDeal {
	d := sales.PDDeal{
		ID: w.ID, Title: w.Title, Value: w.Value, Currency: w.Currency, Status: w.Status,
		PipelineID: w.PipelineID, StageID: w.StageID, Probability: w.Probability,
		AddTime: str(w.AddTime), StageChangeTime: str(w.StageChangeTime),
		WonTime: str(w.WonTime), LostTime: str(w.LostTime),
		ExpectedCloseDate: str(w.ExpectedCloseDate), LostReason: str(w.LostReason),
		OrgName: str(w.OrgName), OwnerName: str(w.OwnerName),
	}
	if w.OrgID != nil {
		d.OrgID = w.OrgID.Value
		if d.OrgName == "" {
			d.OrgName = w.OrgID.Name
		}
	}
	return d
}

// Deals lists every deal that is not deleted, page by page.
func (c *Client) Deals(ctx context.Context) ([]sales.PDDeal, error) {
	out := []sales.PDDeal{}
	var start int64
	for {
		q := url.Values{
			"status": {"all_not_deleted"},
			"limit":  {strconv.Itoa(pageSize)},
			"start":  {strconv.FormatInt(start, 10)},
		}
		env, err := c.do(ctx, http.MethodGet, "/deals", q, nil)
		if err != nil {
			return nil, err
		}
		var page []wireDeal
		if err := c.decode(http.MethodGet, "/deals", env, &page); err != nil {
			return nil, err
		}
		for _, w := range page {
			out = append(out, w.deal())
		}
		p := env.AdditionalData.Pagination
		if !p.More {
			return out, nil
		}
		// A cursor that does not advance would loop forever; treat it as
		// the server's fault rather than returning a silently short list.
		if p.NextStart <= start {
			return nil, &Error{Method: http.MethodGet, Path: "/deals",
				Message: fmt.Sprintf("pagination does not advance (start %d, next_start %d)", start, p.NextStart)}
		}
		start = p.NextStart
	}
}

// created reads the id of a created object.
func (c *Client) created(method, path string, env *envelope) (int64, error) {
	var obj struct {
		ID int64 `json:"id"`
	}
	if err := c.decode(method, path, env, &obj); err != nil {
		return 0, err
	}
	if obj.ID == 0 {
		return 0, &Error{Method: method, Path: path, Message: "no id in the response"}
	}
	return obj.ID, nil
}

// post creates an object and returns its id.
func (c *Client) post(ctx context.Context, path string, body any) (int64, error) {
	env, err := c.do(ctx, http.MethodPost, path, nil, body)
	if err != nil {
		return 0, err
	}
	return c.created(http.MethodPost, path, env)
}

// FindOrCreateOrg returns the organisation named exactly name, creating it
// when there is none, so a repeated push does not duplicate it.
func (c *Client) FindOrCreateOrg(ctx context.Context, name string) (int64, error) {
	q := url.Values{"term": {name}, "exact_match": {"true"}, "fields": {"name"}}
	env, err := c.do(ctx, http.MethodGet, "/organizations/search", q, nil)
	if err != nil {
		return 0, err
	}
	var found struct {
		Items []struct {
			Item struct {
				ID int64 `json:"id"`
			} `json:"item"`
		} `json:"items"`
	}
	if err := c.decode(http.MethodGet, "/organizations/search", env, &found); err != nil {
		return 0, err
	}
	for _, it := range found.Items {
		if it.Item.ID != 0 {
			return it.Item.ID, nil
		}
	}
	return c.post(ctx, "/organizations", map[string]any{"name": name})
}

// CreatePerson creates a person in an organisation, with a work email when
// one is known.
func (c *Client) CreatePerson(ctx context.Context, p NewPerson) (int64, error) {
	body := map[string]any{"name": p.Name}
	if p.OrgID != 0 {
		body["org_id"] = p.OrgID
	}
	if p.Email != "" {
		body["email"] = []map[string]any{{"value": p.Email, "primary": true, "label": "work"}}
	}
	return c.post(ctx, "/persons", body)
}

// CreateDeal creates a deal; zero ids are left out so Pipedrive applies its
// default pipeline and first stage.
func (c *Client) CreateDeal(ctx context.Context, d NewDeal) (int64, error) {
	body := map[string]any{"title": d.Title}
	for k, v := range map[string]int64{"org_id": d.OrgID, "person_id": d.PersonID, "pipeline_id": d.PipelineID, "stage_id": d.StageID} {
		if v != 0 {
			body[k] = v
		}
	}
	return c.post(ctx, "/deals", body)
}

// AddNote attaches an HTML note to a deal and its organisation.
func (c *Client) AddNote(ctx context.Context, dealID, orgID int64, html string) error {
	body := map[string]any{"content": html}
	if dealID != 0 {
		body["deal_id"] = dealID
	}
	if orgID != 0 {
		body["org_id"] = orgID
	}
	_, err := c.post(ctx, "/notes", body)
	return err
}
