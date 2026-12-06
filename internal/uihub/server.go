package uihub

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/portal"
)

// HubAuthHeader names the header that carries the hub's per-start token
// on the routes that write.
const HubAuthHeader = "X-GraphLume-Hub-Token"

// Options wires a hub handler.
type Options struct {
	Catalog  Catalog
	Live     *Live
	Runtimes *Runtimes
	// HomeProject is the project the hub was started for. The pre-hub routes
	// (/api/v1/…) answer for it, so a script written against one portal keeps
	// working.
	HomeProject string
	Version     string
	// Token is required on the attach and detach routes, on top of the
	// guard's loopback and same-origin checks.
	Token string
	// Addr is the address the hub listens on, for the health answer.
	Addr func() string
	// Cleaner is what the Indexes page cleans a project with; nil leaves the
	// cleanup routes answering 404.
	Cleaner Cleaner
	// Enricher starts compiler enrichment from the page's Raise accuracy
	// button; nil leaves that route answering 404.
	Enricher Enricher
}

type server struct {
	Options
	clean cleanState
}

// Handler is the hub: the page under /p/<id>/, that project's API under
// /p/<id>/api/v1/, and the hub's own routes under /api/v1/hub. Everything is
// behind portal.Guard, the single-project portal's protections.
//
// The writes are attach and detach, which change hub.json and nothing else,
// and the cleanup routes (see clean.go), which remove what GraphLume left in a
// registered project and only with the hub token, after a preview, and the
// enrich route (see enrich.go), which starts a project's own `graphlume
// enrich`, only with the hub token. Every index
// is opened read-only, and a project is named only by its registry ID, never
// by a path, so no request can point the hub at a file.
func Handler(o Options) http.Handler {
	s := &server{Options: o}
	assets := portal.Assets()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/hub", s.health)
	mux.HandleFunc("GET /api/v1/hub/projects", s.list)
	mux.HandleFunc("POST /api/v1/hub/projects/{id}", s.attach)
	mux.HandleFunc("DELETE /api/v1/hub/projects/{id}", s.detach)
	mux.HandleFunc("GET /api/v1/hub/clean", s.cleanInventory)
	mux.HandleFunc("POST /api/v1/hub/clean/plan", s.cleanPlan)
	mux.HandleFunc("POST /api/v1/hub/clean/apply", s.cleanApply)
	mux.HandleFunc("POST /api/v1/hub/projects/{id}/enrich", s.enrichStart)
	mux.HandleFunc("/api/v1", s.legacy)
	mux.HandleFunc("/api/v1/", s.legacy)
	mux.HandleFunc("/p/{id}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/p/"+url.PathEscape(r.PathValue("id"))+"/", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/p/{id}/", s.project(assets))
	mux.HandleFunc("/{$}", s.root(assets))
	mux.Handle("GET /{file}", assets)
	return portal.Guard(mux)
}

func (s *server) health(w http.ResponseWriter, _ *http.Request) {
	addr := ""
	if s.Addr != nil {
		addr = s.Addr()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":         "GraphLume",
		"hub":          true,
		"version":      s.Version,
		"pid":          os.Getpid(),
		"address":      addr,
		"home_project": s.HomeProject,
		"token":        s.Token,
		"enrich":       s.Enricher != nil,
	})
}

func (s *server) list(w http.ResponseWriter, _ *http.Request) {
	// Always read fresh: a status (indexed, path missing) can change without
	// any write to the files the live view watches.
	ps, err := s.Catalog.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	type row struct {
		Project
		Open bool `json:"open"` // its index is open in this hub right now
	}
	rows := make([]row, len(ps))
	for i, p := range ps {
		rows[i] = row{Project: p, Open: s.Runtimes.Open(p.ID)}
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": rows, "home_project": s.HomeProject})
}

func (s *server) attach(w http.ResponseWriter, r *http.Request) { s.mutate(w, r, true) }
func (s *server) detach(w http.ResponseWriter, r *http.Request) { s.mutate(w, r, false) }

func (s *server) mutate(w http.ResponseWriter, r *http.Request, attach bool) {
	if s.Token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get(HubAuthHeader)), []byte(s.Token)) != 1 {
		writeErr(w, http.StatusForbidden, "missing or wrong hub token", nil)
		return
	}
	id := r.PathValue("id")
	ps, err := s.Catalog.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	var p *Project
	for i := range ps {
		if ps[i].ID == id {
			p = &ps[i]
			break
		}
	}
	if p == nil {
		writeErr(w, http.StatusNotFound, "no registered project "+id, nil)
		return
	}
	if attach && p.Status != StatusIndexed {
		writeErr(w, http.StatusConflict, fmt.Sprintf("%s is %s; run 'graphlume init' and 'graphlume index' in %s first", id, p.Status, p.Path),
			map[string]any{"project": id, "status": p.Status})
		return
	}
	if err := multirepo.MutateHubState(r.Context(), s.Catalog.Home, func(st *multirepo.HubState) error {
		if attach {
			st.Attach(id)
		} else {
			st.Detach(id)
		}
		return nil
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	if !attach {
		s.Runtimes.Retire(id)
	}
	s.Live.Refresh()
	s.list(w, r)
}

func (s *server) legacy(w http.ResponseWriter, r *http.Request) {
	s.serveAPI(w, r, s.HomeProject, r.URL.Path)
}

func (s *server) project(assets http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		_, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/p/"), "/")
		rest = "/" + rest
		if rest == "/api/v1" || strings.HasPrefix(rest, "/api/v1/") {
			s.serveAPI(w, r, id, rest)
			return
		}
		// The page itself holds no data, so it is served for any ID: a
		// detached project's tab still loads and says so.
		assets.ServeHTTP(w, withPath(r, rest))
	}
}

func (s *server) root(assets http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		target := ""
		if _, ok := s.Live.Lookup(s.HomeProject); ok {
			target = s.HomeProject
		} else if ps, err := s.Catalog.Load(); err == nil {
			for _, p := range ps {
				if p.Attached && p.Status == StatusIndexed {
					target = p.ID
					break
				}
			}
		}
		if target == "" {
			// Nothing to show: the page opens on its Indexes view.
			assets.ServeHTTP(w, r)
			return
		}
		http.Redirect(w, r, "/p/"+url.PathEscape(target)+"/", http.StatusSeeOther)
	}
}

// schemaMismatch is an index whose schema is not this build's. The store's
// ErrSchemaOutdated and ErrSchemaNewer implement it; the hub reads them
// through this interface so that it does not depend on the store.
type schemaMismatch interface {
	error
	ErrorCode() string
	Fix() string
	Versions() (have, want int)
}

func (s *server) serveAPI(w http.ResponseWriter, r *http.Request, id, path string) {
	p, ok := s.Live.Lookup(id)
	if !ok {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("project %s is not attached to this hub", id),
			map[string]any{"detached": true, "project": id, "attach": "graphlume ui attach " + id})
		return
	}
	if p.Status != StatusIndexed {
		writeNoIndex(w, id, string(p.Status), p.Path)
		return
	}
	h, release, err := s.Runtimes.Acquire(r.Context(), p, s.Catalog.IndexPath(p.Path))
	if err != nil {
		// The catalog's status is cached until the registry changes, so an
		// index deleted since it was read reaches the builder, which fails for
		// want of the file: still no_index, not a 502.
		if _, serr := os.Stat(s.Catalog.IndexPath(p.Path)); errors.Is(serr, os.ErrNotExist) {
			writeNoIndex(w, id, string(StatusNotIndexed), p.Path)
			return
		}
		// The hub advises and never migrates: see docs/portal-architecture.md,
		// "Outdated indexes".
		var sm schemaMismatch
		if errors.As(err, &sm) {
			have, want := sm.Versions()
			writeErr(w, http.StatusConflict, sm.Error(), map[string]any{
				"code": sm.ErrorCode(), "fix": sm.Fix(), "project": id,
				"schema": map[string]int{"have": have, "want": want},
			})
			return
		}
		writeErr(w, http.StatusBadGateway, "open "+id+": "+err.Error(), map[string]any{"project": id})
		return
	}
	defer release()
	// One project's failure must not take the others down with the hub.
	defer func() {
		if v := recover(); v != nil {
			if v == http.ErrAbortHandler { //nolint:errorlint // the sentinel is compared by identity, as net/http does
				panic(v)
			}
			writeErr(w, http.StatusInternalServerError, fmt.Sprintf("%s: internal error: %v", id, v), map[string]any{"project": id})
		}
	}()
	h.ServeHTTP(w, withPath(r, path))
}

func withPath(r *http.Request, path string) *http.Request {
	r2 := r.Clone(r.Context())
	r2.URL.Path = path
	r2.URL.RawPath = ""
	return r2
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// writeNoIndex is the 409 for an attached project without an index. Plan 3's
// contract: code and fix at the top level, nothing else.
func writeNoIndex(w http.ResponseWriter, id, status, path string) {
	writeErr(w, http.StatusConflict, fmt.Sprintf("%s has no index (%s); run 'graphlume index' in %s", id, status, path),
		map[string]any{"code": "no_index", "fix": "graphlume index", "project": id})
}

func writeErr(w http.ResponseWriter, code int, msg string, extra map[string]any) {
	body := map[string]any{"error": msg}
	maps.Copy(body, extra)
	writeJSON(w, code, body)
}
