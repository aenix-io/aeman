package pipedrive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testToken = "s3cr3t-token-value"

// fake is a Pipedrive stand-in: it checks the token on every request and
// answers from a handler per "METHOD /path".
type fake struct {
	t        *testing.T
	routes   map[string]http.HandlerFunc
	requests []string
	bodies   map[string]map[string]any
}

func newFake(t *testing.T) (*fake, *Client) {
	f := &fake{t: t, routes: map[string]http.HandlerFunc{}, bodies: map[string]map[string]any{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("api_token"); got != testToken {
			t.Errorf("%s %s: api_token = %q", r.Method, r.URL.Path, got)
		}
		key := r.Method + " " + r.URL.Path
		f.requests = append(f.requests, key+"?"+r.URL.RawQuery)
		if r.Body != nil {
			b, _ := io.ReadAll(r.Body)
			if len(b) > 0 {
				var m map[string]any
				if err := json.Unmarshal(b, &m); err != nil {
					t.Errorf("%s: body is not a JSON object: %s", key, b)
				}
				f.bodies[key] = m
			}
		}
		h, ok := f.routes[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"success":false,"error":"unknown route"}`)
			return
		}
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	c := New(testToken, "acme")
	c.BaseURL = srv.URL
	return f, c
}

func reply(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }
}

func TestConfiguredAndURLs(t *testing.T) {
	c := New(testToken, "acme")
	if !c.Configured() || c.AppURL() != "https://acme.pipedrive.com" || c.DealURL(42) != "https://acme.pipedrive.com/deal/42" {
		t.Fatalf("with a domain: %v %q %q", c.Configured(), c.AppURL(), c.DealURL(42))
	}
	if c.BaseURL != "https://api.pipedrive.com/v1" || c.HTTP == nil || c.HTTP.Timeout != 30*time.Second {
		t.Fatalf("defaults: %q %+v", c.BaseURL, c.HTTP)
	}
	bare := New("", "")
	if bare.Configured() || bare.AppURL() != "" || bare.DealURL(42) != "" {
		t.Fatalf("without token or domain nothing is configured and no link is made")
	}
}

func TestPipelinesAndStages(t *testing.T) {
	f, c := newFake(t)
	f.routes["GET /pipelines"] = reply(`{"success":true,"data":[{"id":1,"name":"Direct","active":true}]}`)
	f.routes["GET /stages"] = reply(`{"success":true,"data":[{"id":11,"pipeline_id":1,"name":"Qualified","order_nr":2,"deal_probability":40}]}`)
	ps, err := c.Pipelines(context.Background())
	if err != nil || len(ps) != 1 || ps[0].ID != 1 || ps[0].Name != "Direct" {
		t.Fatalf("pipelines: %+v %v", ps, err)
	}
	ss, err := c.Stages(context.Background())
	if err != nil || len(ss) != 1 || ss[0].PipelineID != 1 || ss[0].Order != 2 || ss[0].Probability != 40 {
		t.Fatalf("stages: %+v %v", ss, err)
	}
}

func TestDealsFollowPaginationAndMapNullables(t *testing.T) {
	f, c := newFake(t)
	f.routes["GET /deals"] = func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("status") != "all_not_deleted" || q.Get("limit") != "500" {
			t.Errorf("deals query: %s", r.URL.RawQuery)
		}
		switch q.Get("start") {
		case "0":
			_, _ = io.WriteString(w, `{"success":true,"data":[
				{"id":1,"title":"A","value":100,"currency":"EUR","status":"open","pipeline_id":1,"stage_id":11,
				 "probability":null,"add_time":"2026-11-01 10:00:00","org_id":{"name":"Acme","value":7},
				 "org_name":"","owner_name":"Ann","expected_close_date":null,"lost_reason":null}],
				"additional_data":{"pagination":{"start":0,"limit":500,"more_items_in_collection":true,"next_start":500}}}`)
		case "500":
			_, _ = io.WriteString(w, `{"success":true,"data":[
				{"id":2,"title":"B","value":5,"status":"lost","probability":60,"org_id":null,"org_name":"Solo Ltd",
				 "lost_reason":"price","lost_time":"2026-11-02 00:00:00","expected_close_date":"2026-12-01"}],
				"additional_data":{"pagination":{"start":500,"limit":500,"more_items_in_collection":false}}}`)
		default:
			t.Errorf("unexpected start %q", q.Get("start"))
		}
	}
	ds, err := c.Deals(context.Background())
	if err != nil || len(ds) != 2 {
		t.Fatalf("deals: %+v %v", ds, err)
	}
	a, b := ds[0], ds[1]
	if a.OrgID != 7 || a.OrgName != "Acme" || a.OwnerName != "Ann" || a.Probability != nil || a.Currency != "EUR" || a.ExpectedCloseDate != "" {
		t.Errorf("org name falls back to org_id.name, null probability stays nil: %+v", a)
	}
	if b.OrgID != 0 || b.OrgName != "Solo Ltd" || b.Probability == nil || *b.Probability != 60 || b.LostReason != "price" || b.ExpectedCloseDate != "2026-12-01" {
		t.Errorf("null org_id leaves no id: %+v", b)
	}
}

func TestDealsEmptyDataIsAnEmptyList(t *testing.T) {
	f, c := newFake(t)
	f.routes["GET /deals"] = reply(`{"success":true,"data":null,"additional_data":{"pagination":{"more_items_in_collection":false}}}`)
	ds, err := c.Deals(context.Background())
	if err != nil || ds == nil || len(ds) != 0 {
		t.Fatalf("Pipedrive sends null for no deals: %+v %v", ds, err)
	}
}

func TestFindOrCreateOrg(t *testing.T) {
	t.Run("an exact match is reused", func(t *testing.T) {
		f, c := newFake(t)
		f.routes["GET /organizations/search"] = func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			if q.Get("term") != "Acme & Co" || q.Get("exact_match") != "true" || q.Get("fields") != "name" {
				t.Errorf("search query: %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `{"success":true,"data":{"items":[{"result_score":1,"item":{"id":7,"name":"Acme & Co"}}]}}`)
		}
		id, err := c.FindOrCreateOrg(context.Background(), "Acme & Co")
		if err != nil || id != 7 {
			t.Fatalf("id %d err %v", id, err)
		}
		if _, posted := f.bodies["POST /organizations"]; posted {
			t.Fatal("must not create when found")
		}
	})
	t.Run("no match creates it", func(t *testing.T) {
		f, c := newFake(t)
		f.routes["GET /organizations/search"] = reply(`{"success":true,"data":{"items":[]}}`)
		f.routes["POST /organizations"] = reply(`{"success":true,"data":{"id":8}}`)
		id, err := c.FindOrCreateOrg(context.Background(), "Acme")
		if err != nil || id != 8 || f.bodies["POST /organizations"]["name"] != "Acme" {
			t.Fatalf("id %d err %v body %v", id, err, f.bodies["POST /organizations"])
		}
	})
}

func TestCreatePerson(t *testing.T) {
	t.Run("with an email", func(t *testing.T) {
		f, c := newFake(t)
		f.routes["POST /persons"] = reply(`{"success":true,"data":{"id":31}}`)
		id, err := c.CreatePerson(context.Background(), NewPerson{Name: "Ann", Email: "ann@acme.io", OrgID: 7})
		if err != nil || id != 31 {
			t.Fatalf("id %d err %v", id, err)
		}
		body := f.bodies["POST /persons"]
		want := `{"email":[{"label":"work","primary":true,"value":"ann@acme.io"}],"name":"Ann","org_id":7}`
		if got, _ := json.Marshal(body); string(got) != want {
			t.Fatalf("body %s, want %s", got, want)
		}
	})
	t.Run("without an email sends none", func(t *testing.T) {
		f, c := newFake(t)
		f.routes["POST /persons"] = reply(`{"success":true,"data":{"id":32}}`)
		if _, err := c.CreatePerson(context.Background(), NewPerson{Name: "Bob", OrgID: 7}); err != nil {
			t.Fatal(err)
		}
		if _, has := f.bodies["POST /persons"]["email"]; has {
			t.Fatalf("empty email must be omitted: %v", f.bodies["POST /persons"])
		}
	})
}

func TestCreateDealOmitsZeroIDs(t *testing.T) {
	cases := []struct {
		name string
		deal NewDeal
		want string
	}{
		{"pipeline and stage named", NewDeal{Title: "Acme — Cozystack", OrgID: 7, PersonID: 31, PipelineID: 2, StageID: 21},
			`{"org_id":7,"person_id":31,"pipeline_id":2,"stage_id":21,"title":"Acme — Cozystack"}`},
		{"Pipedrive's default pipeline when none is named", NewDeal{Title: "Acme", OrgID: 7},
			`{"org_id":7,"title":"Acme"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newFake(t)
			f.routes["POST /deals"] = reply(`{"success":true,"data":{"id":55}}`)
			id, err := c.CreateDeal(context.Background(), tc.deal)
			if err != nil || id != 55 {
				t.Fatalf("id %d err %v", id, err)
			}
			if got, _ := json.Marshal(f.bodies["POST /deals"]); string(got) != tc.want {
				t.Fatalf("body %s, want %s", got, tc.want)
			}
		})
	}
}

func TestAddNote(t *testing.T) {
	f, c := newFake(t)
	f.routes["POST /notes"] = reply(`{"success":true,"data":{"id":1}}`)
	if err := c.AddNote(context.Background(), 55, 7, "<p>history</p>"); err != nil {
		t.Fatal(err)
	}
	b := f.bodies["POST /notes"]
	if b["content"] != "<p>history</p>" || b["deal_id"] != float64(55) || b["org_id"] != float64(7) || len(b) != 3 {
		t.Fatalf("body %v", b)
	}
}

func TestErrorsNameTheCallAndNeverTheToken(t *testing.T) {
	cases := []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{"a non-2xx status carries Pipedrive's error text",
			func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"success":false,"error":"You need to be authorized to make this request."}`)
			},
			"GET /pipelines: 401: You need to be authorized"},
		{"success false on a 200 is an error too",
			reply(`{"success":false,"error":"Pipeline is broken"}`),
			"GET /pipelines: Pipeline is broken"},
		{"a non-JSON error body still names the status",
			func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = io.WriteString(w, "<html>bad gateway</html>")
			},
			"GET /pipelines: 502"},
		{"an error page echoing the token is redacted",
			func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = fmt.Fprintf(w, `{"success":false,"error":"bad request %s"}`, r.URL.String())
			},
			"GET /pipelines: 400: bad request"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newFake(t)
			f.routes["GET /pipelines"] = tc.handler
			_, err := c.Pipelines(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
			if strings.Contains(err.Error(), testToken) {
				t.Fatalf("the token leaked: %v", err)
			}
		})
	}
}

func TestTransportErrorsDoNotLeakTheToken(t *testing.T) {
	t.Run("unreachable host", func(t *testing.T) {
		c := New(testToken, "")
		c.BaseURL = "http://127.0.0.1:1" // nothing listens there
		_, err := c.Stages(context.Background())
		if err == nil || strings.Contains(err.Error(), testToken) || !strings.Contains(err.Error(), "GET /stages") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("a context deadline stays detectable", func(t *testing.T) {
		f, c := newFake(t)
		f.routes["GET /stages"] = func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		_, err := c.Stages(ctx)
		if err == nil || strings.Contains(err.Error(), testToken) {
			t.Fatalf("err = %v", err)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("a timeout must unwrap to context.DeadlineExceeded: %v", err)
		}
	})
}

func TestPaginationStopsOnARepeatedStart(t *testing.T) {
	// A server that keeps saying "more" with the same next_start must not
	// spin the client forever.
	f, c := newFake(t)
	calls := 0
	f.routes["GET /deals"] = func(w http.ResponseWriter, r *http.Request) {
		calls++
		start, _ := strconv.Atoi(r.URL.Query().Get("start"))
		_, _ = fmt.Fprintf(w, `{"success":true,"data":[{"id":%d}],"additional_data":{"pagination":{"more_items_in_collection":true,"next_start":%d}}}`, calls, start)
	}
	if _, err := c.Deals(context.Background()); err == nil || calls > 2 {
		t.Fatalf("calls %d err %v", calls, err)
	}
}
