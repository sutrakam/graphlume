package uihub

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/httpx"
	"github.com/satyendrakumarsingh/graphlume/internal/mcp"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/portal"
	"github.com/satyendrakumarsingh/graphlume/internal/restapi"
)

// HubAuthHeader names the header that carries the hub's per-start token.
// A script sends it; a browser holds the session cookie instead (see
// SessionCookie). No route returns the token (see tokenOK).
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
	// Token is required, as HubAuthHeader or as the session cookie it signs,
	// on every route that reads project data or writes, on top of the guard's
	// loopback and same-origin checks.
	Token string
	// LoginDir is where one-time login codes are read from (see
	// WriteLoginCode); "" accepts none.
	LoginDir string
	// Addr is the address the hub listens on, for the health answer.
	Addr func() string
	// Cleaner is what the Indexes page cleans a project with; nil leaves the
	// cleanup routes answering 404.
	Cleaner Cleaner
	// Enricher starts compiler enrichment from the page's Raise accuracy
	// button; nil leaves that route answering 404.
	Enricher Enricher
	// Revision is the state token of one project's answers, read without
	// opening a runtime (the page's freshness poll); nil falls back to the
	// index file's size and modification time.
	Revision func(ctx context.Context, p Project) string
	// Audit, when set, receives one record per tool call the hub answers
	// (POST /p/<id>/api/v1/tools/<name>), written by the same auditor the REST
	// API's calls go through: tool, outcome and argument shape, never values.
	// Nil records nothing.
	Audit *mcp.AuditLog
	// Stop ends the hub process; nil leaves POST /api/v1/hub/stop answering 404.
	Stop func()
}

type server struct {
	Options
	clean cleanState
}

// Handler is the hub: the page under /p/<id>/, that project's API under
// /p/<id>/api/v1/, and the hub's own routes under /api/v1/hub. Everything is
// behind portal.Guard, the single-project portal's protections.
//
// Every route that answers with project data needs the hub token, as
// HubAuthHeader or as the session cookie /login and ?hub_token= set (see
// session.go). Only health (GET /api/v1/hub) and the page's static files
// answer without it.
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
	mux.HandleFunc("POST /api/v1/hub/stop", s.stop)
	mux.HandleFunc("GET /login", s.login)
	mux.HandleFunc("GET /api/v1/hub/projects", s.read(s.list))
	mux.HandleFunc("GET /api/v1/hub/search", s.read(s.search))
	mux.HandleFunc("POST /api/v1/hub/projects/{id}", s.attach)
	mux.HandleFunc("DELETE /api/v1/hub/projects/{id}", s.detach)
	mux.HandleFunc("GET /api/v1/hub/clean", s.read(s.cleanInventory))
	mux.HandleFunc("POST /api/v1/hub/clean/plan", s.cleanPlan)
	mux.HandleFunc("POST /api/v1/hub/clean/apply", s.cleanApply)
	mux.HandleFunc("POST /api/v1/hub/projects/{id}/enrich", s.enrichStart)
	mux.HandleFunc("/api/v1", s.read(s.legacy))
	mux.HandleFunc("/api/v1/", s.read(s.legacy))
	mux.HandleFunc("/p/{id}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/p/"+url.PathEscape(r.PathValue("id"))+"/", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/p/{id}/", s.project(assets))
	mux.HandleFunc("/{$}", s.root(assets))
	mux.Handle("GET /{file}", assets)
	return portal.Guard(httpx.Gzip(s.withLogin(mux)))
}

func (s *server) health(w http.ResponseWriter, r *http.Request) {
	addr := ""
	if s.Addr != nil {
		addr = s.Addr()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":         "GraphLume",
		"hub":          true,
		"version":      s.Version,
		"pid":          os.Getpid(),
		"owner":        OwnerID(),
		"address":      addr,
		"home_project": s.HomeProject,
		// Whether this request carries the hub token. The token itself is
		// never in this answer: anyone on the machine may ask for it, and the
		// token is what the writing routes check (see tokenOK).
		"authorised": s.tokenOK(r),
		"enrich":     s.Enricher != nil,
		"can_stop":   s.Stop != nil,
	})
}

// stop ends the hub on the page's request. It needs the hub token like every
// write, answers first, and stops after the answer has been sent.
func (s *server) stop(w http.ResponseWriter, r *http.Request) {
	if !s.authorised(w, r) {
		return
	}
	if s.Stop == nil {
		writeErr(w, http.StatusNotFound, "this hub cannot be stopped from the page", nil)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"stopping": true, "version": s.Version})
	go s.Stop()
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

// tokenOK reports whether r carries this hub's token, in HubAuthHeader or
// as the session cookie it signs. The token reaches a browser only through
// the URL `graphlume ui` prints (?hub_token=…, which the hub trades for the
// cookie and takes out of the address) or a one-time code (--open); the
// command reads it from a file only this user can read; no route returns it.
func (s *server) tokenOK(r *http.Request) bool {
	if s.Token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(r.Header.Get(HubAuthHeader)), []byte(s.Token)) == 1 || s.sessionOK(r)
}

func (s *server) mutate(w http.ResponseWriter, r *http.Request, attach bool) {
	if !s.authorised(w, r) {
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
			if !s.authorisedRead(r) {
				writeLoginNeeded(w)
				return
			}
			if rest == "/api/v1/revision" && r.Method == http.MethodGet {
				s.revision(w, r, id)
				return
			}
			if rest == "/api/v1/events" && r.Method == http.MethodGet {
				s.events(w, r, id)
				return
			}
			if rest == "/api/v1/config" && r.Method == http.MethodGet {
				s.settings(w, r, id)
				return
			}
			if rest == "/api/v1/source" && r.Method == http.MethodGet {
				s.source(w, r, id)
				return
			}
			// The project's API answers with links under its own prefix, not
			// the home project's /api/v1.
			s.serveAPI(w, restapi.WithPrefix(r, "/p/"+url.PathEscape(id)), id, rest)
			return
		}
		// Studio, under the project's own address. It is the project's runtime
		// that answers (see the cli's runtime builder), so the session, the 409
		// answers and the runtime pool are the API's own.
		if rest == "/studio" {
			http.Redirect(w, r, "/p/"+url.PathEscape(id)+"/studio/", http.StatusMovedPermanently)
			return
		}
		if strings.HasPrefix(rest, "/studio/") {
			if !s.authorisedRead(r) {
				writeLoginNeeded(w)
				return
			}
			s.serveAPI(w, restapi.WithPrefix(r, "/p/"+url.PathEscape(id)+"/studio"), id, rest)
			return
		}
		// The page itself holds no data, so it is served for any ID: a
		// detached project's tab still loads and says so.
		assets.ServeHTTP(w, withPath(r, rest))
	}
}

func (s *server) root(assets http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authorisedRead(r) {
			// Which project to open is project data: without a session the
			// page opens and says how to get one.
			assets.ServeHTTP(w, r)
			return
		}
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
	name, isCall := strings.CutPrefix(path, restapi.BasePath+"/tools/")
	if s.Audit == nil || !isCall || name == "" || strings.Contains(name, "/") || r.Method != http.MethodPost {
		s.serveProject(w, r, id, path)
		return
	}
	var args []byte
	if r.Body != nil {
		args, _ = io.ReadAll(io.LimitReader(r.Body, restapi.MaxBodyBytes+1))
		_ = r.Body.Close()
		r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(args), http.NoBody))
	}
	if len(args) > restapi.MaxBodyBytes {
		args = args[:restapi.MaxBodyBytes]
	}
	started := time.Now()
	rec := &startedWriter{ResponseWriter: w}
	defer func() {
		outcome := "ok"
		if rec.code >= 400 {
			outcome = "tool_error"
		}
		s.Audit.Record(mcp.AuditEvent{
			Time:       started.UTC().Format(time.RFC3339),
			Transport:  "portal",
			Tool:       name,
			Repo:       id,
			DurationMS: time.Since(started).Milliseconds(),
			Outcome:    outcome,
		}.WithArguments(args))
	}()
	s.serveProject(rec, r, id, path)
}

func (s *server) serveProject(w http.ResponseWriter, r *http.Request, id, path string) {
	p, ok := s.Live.Lookup(id)
	if !ok {
		if _, registered := s.Live.Registered(id); registered {
			writeErr(w, http.StatusNotFound, fmt.Sprintf("project %s is not attached to this hub", id),
				map[string]any{"code": "detached", "detached": true, "registered": true, "project": id,
					"attach": "graphlume ui attach " + ShellQuote(id)})
			return
		}
		writeErr(w, http.StatusNotFound, fmt.Sprintf("no project %s is registered; 'graphlume ui projects' lists them", id),
			map[string]any{"code": "unknown_project", "detached": true, "registered": false, "project": id})
		return
	}
	// The catalog's status is cached until the registry changes, so the
	// directory is looked at again: a moved project is not "not indexed".
	if p.Status == StatusUnreachable {
		writeErr(w, http.StatusServiceUnavailable,
			fmt.Sprintf("%s did not answer within %v (%s); is its disk or network mount reachable?", id, DefaultStatTimeout, p.Path),
			map[string]any{"code": "unreachable", "project": id})
		return
	}
	if p.Status == StatusPathMissing || !isDir(p.Path) {
		writePathMissing(w, id, p.Path)
		return
	}
	if p.Status != StatusIndexed {
		writeNoIndex(w, id, string(p.Status), p.Path)
		return
	}
	h, release, err := s.Runtimes.Acquire(r.Context(), p, s.Catalog.IndexFor(p))
	if err != nil {
		if errors.Is(err, ErrHeld) {
			writeErr(w, http.StatusServiceUnavailable, fmt.Sprintf("%s is being cleaned up; try again when the cleanup ends", id),
				map[string]any{"code": "cleaning", "project": id})
			return
		}
		// An index deleted, or a directory moved, since the catalog was read
		// reaches the builder, which fails for want of the file: still
		// no_index or path_missing, not a server error.
		if !isDir(p.Path) {
			writePathMissing(w, id, p.Path)
			return
		}
		if _, serr := os.Stat(s.Catalog.IndexFor(p)); errors.Is(serr, os.ErrNotExist) {
			writeNoIndex(w, id, string(StatusNotIndexed), p.Path)
			return
		}
		var corrupt *IndexCorruptError
		if errors.As(err, &corrupt) {
			writeErr(w, http.StatusConflict, corrupt.Error(), map[string]any{
				"code": "index_corrupt", "fix": "graphlume init && graphlume index", "project": id,
			})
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
		writeErr(w, http.StatusInternalServerError, "open "+id+": "+err.Error(),
			map[string]any{"code": "index_open_failed", "project": id})
		return
	}
	defer release()
	tw := &startedWriter{ResponseWriter: w}
	// One project's failure must not take the others down with the hub.
	defer func() {
		if v := recover(); v != nil {
			if v == http.ErrAbortHandler { //nolint:errorlint // the sentinel is compared by identity, as net/http does
				panic(v)
			}
			if tw.started {
				// Part of an answer is already sent; an error appended to it
				// would be a corrupt body. Abort the response so the client
				// sees it failed.
				panic(http.ErrAbortHandler)
			}
			writeErr(w, http.StatusInternalServerError, fmt.Sprintf("%s: internal error: %v", id, v), map[string]any{"project": id})
		}
	}()
	h.ServeHTTP(tw, withPath(r, path))
}

// startedWriter records whether a response has begun.
type startedWriter struct {
	http.ResponseWriter
	started bool
	code    int // the status sent; 0 until a header is written (an implicit 200)
}

func (w *startedWriter) WriteHeader(code int) {
	w.started = true
	w.code = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *startedWriter) Write(b []byte) (int, error) {
	w.started = true
	return w.ResponseWriter.Write(b)
}

func (w *startedWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		w.started = true
		f.Flush()
	}
}

func (w *startedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func isDir(path string) bool {
	if path == "" {
		return false
	}
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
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

// writePathMissing is the 409 for an attached project whose directory is
// gone: moved or deleted. Running index there cannot help; detaching it (or
// moving the directory back) does.
func writePathMissing(w http.ResponseWriter, id, path string) {
	where := path
	if where == "" {
		where = "its directory (it is no longer registered)"
	}
	writeErr(w, http.StatusConflict, fmt.Sprintf("the directory of %s is missing: %s; move it back, or detach the project", id, where),
		map[string]any{"code": "path_missing", "fix": "graphlume ui detach " + ShellQuote(id), "project": id})
}

func writeErr(w http.ResponseWriter, code int, msg string, extra map[string]any) {
	body := map[string]any{"error": msg}
	maps.Copy(body, extra)
	writeJSON(w, code, body)
}

// IndexCorruptError is a project index SQLite cannot read. The builder wraps
// the store's error in it, so the hub can name the fix without depending on
// the store.
type IndexCorruptError struct{ Err error }

func (e *IndexCorruptError) Error() string { return e.Err.Error() }
func (e *IndexCorruptError) Unwrap() error { return e.Err }

// ShellQuote makes s one word for a POSIX shell: as it is when it holds only
// characters no shell treats specially, otherwise in single quotes. A
// registry ID is a directory name and may hold a space or a quote.
func ShellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool { return !shellSafe(r) }) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func shellSafe(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	}
	return strings.ContainsRune("-_.,:/@%+=", r)
}
