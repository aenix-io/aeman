package sales

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	model "github.com/aenix-io/aeman/pkg/sales"
)

// Visitor is who calls and what they may do with the sales repository.
type Visitor struct {
	Login    string
	CanRead  bool
	CanWrite bool
}

// Authorizer decides a request's visitor; an error means not signed in.
type Authorizer func(r *http.Request) (Visitor, error)

// Handler serves /api/sales.
type Handler struct {
	svc  *Service
	auth Authorizer
}

// NewHandler builds the REST surface over the service.
func NewHandler(svc *Service, auth Authorizer) *Handler { return &Handler{svc: svc, auth: auth} }

// problem is the board's problem+json shape (RFC 9457), so one client
// reads the errors of both surfaces.
type problem struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail"`
	Code   string `json:"code"`
}

func writeProblem(w http.ResponseWriter, status int, code, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(problem{Type: "about:blank", Title: http.StatusText(status), Status: status, Detail: detail, Code: code})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	if e, ok := asError(err); ok {
		writeProblem(w, e.Status, e.Code, e.Detail)
		return
	}
	writeProblem(w, http.StatusInternalServerError, "internal", err.Error())
}

// StateResponse is GET /api/sales/state.
type StateResponse struct {
	model.View
	Me        string        `json:"me"`
	CanWrite  bool          `json:"can_write"`
	Pipedrive PipedriveInfo `json:"pipedrive"`
}

// PipedriveInfo says whether Pipedrive is connected and where.
type PipedriveInfo struct {
	Configured bool   `json:"configured"`
	URL        string `json:"url,omitempty"`
	ReadOnly   bool   `json:"read_only,omitempty"`
}

// Register adds the routes to mux.
func (h *Handler) Register(mux *http.ServeMux) {
	h.registerReads(mux)
	h.registerCompanies(mux)
	h.registerPeople(mux)
	h.registerRecords(mux)
	h.registerAdmin(mux)
	mux.HandleFunc("/api/sales/", func(w http.ResponseWriter, r *http.Request) {
		writeProblem(w, http.StatusNotFound, "unknownRoute", "no such route: "+r.Method+" "+r.URL.Path)
	})
}

// route is a handler that knows its visitor.
type route func(http.ResponseWriter, *http.Request, Visitor)

func (h *Handler) read(fn route) http.HandlerFunc  { return h.guard(false, fn) }
func (h *Handler) write(fn route) http.HandlerFunc { return h.guard(true, fn) }

func (h *Handler) registerReads(mux *http.ServeMux) {
	read := h.read

	mux.HandleFunc("GET /api/sales/state", read(func(w http.ResponseWriter, _ *http.Request, v Visitor) {
		ok, url := h.svc.PipedriveInfo()
		writeJSON(w, http.StatusOK, StateResponse{View: h.svc.View(), Me: v.Login, CanWrite: v.CanWrite, Pipedrive: PipedriveInfo{Configured: ok, URL: url, ReadOnly: h.svc.PipedriveReadOnly}})
	}))
	mux.HandleFunc("GET /api/sales/progress", read(func(w http.ResponseWriter, r *http.Request, _ Visitor) {
		weeks, _ := strconv.Atoi(r.URL.Query().Get("weeks"))
		p, err := h.svc.Progress(r.URL.Query().Get("segment"), weeks)
		reply(w, http.StatusOK, p, err)
	}))
	mux.HandleFunc("GET /api/sales/pipeline", read(func(w http.ResponseWriter, r *http.Request, _ Visitor) {
		rep, err := h.svc.Report(r.Context(), r.URL.Query().Get("refresh") != "")
		reply(w, http.StatusOK, rep, err)
	}))
}

func (h *Handler) registerCompanies(mux *http.ServeMux) {
	write := h.write

	mux.HandleFunc("POST /api/sales/companies", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		var in CompanyInput
		if decode(w, r, &in) {
			c, err := h.svc.CreateCompany(v.Login, in)
			reply(w, http.StatusCreated, c, err)
		}
	}))
	mux.HandleFunc("PATCH /api/sales/companies/{id}", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		var in CompanyInput
		if decode(w, r, &in) {
			c, err := h.svc.UpdateCompany(v.Login, r.PathValue("id"), in)
			reply(w, http.StatusOK, c, err)
		}
	}))
	mux.HandleFunc("DELETE /api/sales/companies/{id}", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		replyEmpty(w, h.svc.DeleteCompany(v.Login, r.PathValue("id")))
	}))
	mux.HandleFunc("POST /api/sales/companies/{id}/pass", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		var in struct {
			Research bool   `json:"research"`
			People   bool   `json:"people"`
			Note     string `json:"note"`
		}
		if decode(w, r, &in) {
			c, err := h.svc.Pass(v.Login, r.PathValue("id"), in.Research, in.People, in.Note)
			reply(w, http.StatusOK, c, err)
		}
	}))
	mux.HandleFunc("POST /api/sales/companies/{id}/push", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		var in struct {
			PersonIDs []string `json:"person_ids"`
		}
		if decode(w, r, &in) {
			res, err := h.svc.Push(r.Context(), v.Login, r.PathValue("id"), in.PersonIDs)
			reply(w, http.StatusOK, res, err)
		}
	}))
}

func (h *Handler) registerPeople(mux *http.ServeMux) {
	write := h.write

	mux.HandleFunc("POST /api/sales/people", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		var in PersonInput
		if decode(w, r, &in) {
			p, err := h.svc.CreatePerson(v.Login, in)
			reply(w, http.StatusCreated, p, err)
		}
	}))
	mux.HandleFunc("PATCH /api/sales/people/{id}", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		var in PersonInput
		if decode(w, r, &in) {
			p, err := h.svc.UpdatePerson(v.Login, r.PathValue("id"), in)
			reply(w, http.StatusOK, p, err)
		}
	}))
	mux.HandleFunc("DELETE /api/sales/people/{id}", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		replyEmpty(w, h.svc.DeletePerson(v.Login, r.PathValue("id")))
	}))
	mux.HandleFunc("POST /api/sales/people/{id}/move", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		var in MoveInput
		if decode(w, r, &in) {
			p, err := h.svc.MovePerson(v.Login, r.PathValue("id"), in)
			reply(w, http.StatusOK, p, err)
		}
	}))
}

func (h *Handler) registerRecords(mux *http.ServeMux) {
	write := h.write

	mux.HandleFunc("POST /api/sales/touches", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		var in TouchInput
		if decode(w, r, &in) {
			t, err := h.svc.LogTouch(v.Login, in)
			reply(w, http.StatusCreated, t, err)
		}
	}))
	mux.HandleFunc("DELETE /api/sales/touches/{id}", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		replyEmpty(w, h.svc.DeleteTouch(v.Login, r.PathValue("id")))
	}))

	mux.HandleFunc("POST /api/sales/signals", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		var in SignalInput
		if !decode(w, r, &in) {
			return
		}
		res, err := h.svc.AddSignals(v.Login, "manual", []SignalInput{in})
		switch {
		case err != nil:
			writeErr(w, err)
		case len(res.Added) == 0:
			detail := "not recorded"
			if len(res.Skipped) > 0 {
				detail = res.Skipped[0]
			}
			writeProblem(w, http.StatusConflict, "signalRefused", detail)
		default:
			writeJSON(w, http.StatusCreated, res.Added[0])
		}
	}))
	mux.HandleFunc("PATCH /api/sales/signals/{id}", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		var in SignalInput
		if decode(w, r, &in) {
			x, err := h.svc.UpdateSignal(v.Login, r.PathValue("id"), in)
			reply(w, http.StatusOK, x, err)
		}
	}))
	mux.HandleFunc("DELETE /api/sales/signals/{id}", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		replyEmpty(w, h.svc.DeleteSignal(v.Login, r.PathValue("id")))
	}))

	mux.HandleFunc("POST /api/sales/events", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		var in EventInput
		if decode(w, r, &in) {
			e, err := h.svc.CreateEvent(v.Login, in)
			reply(w, http.StatusCreated, e, err)
		}
	}))
	mux.HandleFunc("PATCH /api/sales/events/{id}", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		var in EventInput
		if decode(w, r, &in) {
			e, err := h.svc.UpdateEvent(v.Login, r.PathValue("id"), in)
			reply(w, http.StatusOK, e, err)
		}
	}))
	mux.HandleFunc("DELETE /api/sales/events/{id}", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		replyEmpty(w, h.svc.DeleteEvent(v.Login, r.PathValue("id")))
	}))
}

func (h *Handler) registerAdmin(mux *http.ServeMux) {
	write := h.write

	mux.HandleFunc("PATCH /api/sales/settings", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		st := h.svc.store.Data().Settings
		if decode(w, r, &st) {
			out, err := h.svc.UpdateSettings(v.Login, st)
			reply(w, http.StatusOK, out, err)
		}
	}))
	mux.HandleFunc("POST /api/sales/import", write(func(w http.ResponseWriter, r *http.Request, v Visitor) {
		var in struct {
			CSV     string `json:"csv"`
			Segment string `json:"segment"`
			Tier    int    `json:"tier"`
			DryRun  bool   `json:"dry_run"`
		}
		if decode(w, r, &in) {
			plan, err := h.svc.ImportCSV(v.Login, in.CSV, in.Segment, in.Tier, in.DryRun)
			reply(w, http.StatusOK, plan, err)
		}
	}))
}

// guard admits a visitor who may read (and, for a write, write) the sales
// repository.
func (h *Handler) guard(write bool, fn route) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := h.auth(r)
		switch {
		case err != nil:
			writeProblem(w, http.StatusUnauthorized, "notAuthenticated", "not authenticated: "+err.Error())
		case !v.CanRead:
			writeProblem(w, http.StatusForbidden, "noSalesAccess", "this account cannot read the sales repository")
		case write && !v.CanWrite:
			writeProblem(w, http.StatusForbidden, "readOnly", "this account can read the sales repository but not write to it")
		default:
			fn(w, r.WithContext(context.WithValue(r.Context(), visitorKey{}, v)), v)
		}
	}
}

type visitorKey struct{}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeProblem(w, http.StatusRequestEntityTooLarge, "tooLarge", "the body is too large")
			return false
		}
		writeProblem(w, http.StatusBadRequest, "badJSON", "the body is not the JSON this route takes: "+err.Error())
		return false
	}
	return true
}

func reply(w http.ResponseWriter, status int, v any, err error) {
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, status, v)
}

func replyEmpty(w http.ResponseWriter, err error) {
	if err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
