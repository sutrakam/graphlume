package uihub

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

// Cleanup from the page. The hub does not know what GraphLume leaves in a
// project; the Cleaner it is given does (the same code `graphlume clean`
// runs). What the hub adds is the safety of a page that can delete:
//
//   - a project is named only by its registry ID, never by a path;
//   - nothing is done without the hub token, on top of the guard's loopback
//     and same-origin checks;
//   - what is applied is what was previewed: a plan is stored under an id for
//     a few minutes, applied once, and refused if the project changed since;
//   - a project's open index is closed before its files are removed, and
//     only one cleanup runs at a time.
//
// Nothing machine-wide is offered here: not the agent registrations every
// project shares, not ~/.graphlume that the hub itself runs from.

// CleanRow is what GraphLume holds in one registered project.
type CleanRow struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Path       string   `json:"path"`
	Missing    bool     `json:"missing,omitempty"`
	Attached   bool     `json:"attached"`
	Present    []string `json:"present"`
	IndexBytes int64    `json:"index_bytes"`
	Refused    string   `json:"refused,omitempty"`
}

// CleanItem is one thing a part did, or would do.
type CleanItem struct {
	Part string `json:"part"`
	Text string `json:"text"`
}

// CleanProject is what a cleanup does, or did, to one project.
type CleanProject struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"`
	Path    string      `json:"path"`
	Missing bool        `json:"missing,omitempty"`
	Skipped string      `json:"skipped,omitempty"`
	Actions []CleanItem `json:"actions"`
	Error   string      `json:"error,omitempty"`
}

// Cleaner is what the hub cleans with.
type Cleaner interface {
	// Inventory lists every registered project and what it holds.
	Inventory() ([]CleanRow, error)
	// Run plans (dryRun) or applies the parts on the projects named by their
	// registry IDs.
	Run(ids, parts []string, dryRun bool) ([]CleanProject, error)
}

// CleanPlan is a preview, to be applied by its ID.
type CleanPlan struct {
	ID       string         `json:"plan_id"`
	Parts    []string       `json:"parts"`
	Projects []CleanProject `json:"projects"`
	Expires  time.Time      `json:"expires"`
}

// CleanResult is what applying a plan did.
type CleanResult struct {
	Parts    []string       `json:"parts"`
	Projects []CleanProject `json:"projects"`
	Failed   int            `json:"failed"`
}

// planLife is how long a preview can still be applied; a variable for the tests.
var planLife = 3 * time.Minute

// cleanHoldWait bounds how long a cleanup waits for requests reading a
// project to finish before it gives up.
const cleanHoldWait = 10 * time.Second

type storedPlan struct {
	ids, parts []string
	digest     string
	expires    time.Time
}

// cleanState is the hub's plans and the lock that keeps cleanups one at a time.
type cleanState struct {
	mu    sync.Mutex
	plans map[string]storedPlan
	run   sync.Mutex
}

func (s *server) cleanOn(w http.ResponseWriter) bool {
	if s.Cleaner == nil {
		writeErr(w, http.StatusNotFound, "cleanup is not available in this hub", nil)
		return false
	}
	return true
}

func (s *server) authorised(w http.ResponseWriter, r *http.Request) bool {
	if !s.tokenOK(r) {
		writeErr(w, http.StatusForbidden, "missing or wrong hub token", nil)
		return false
	}
	return true
}

func (s *server) cleanInventory(w http.ResponseWriter, _ *http.Request) {
	if !s.cleanOn(w) {
		return
	}
	rows, err := s.Cleaner.Inventory()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	// Whether the hub serves a project is the hub's to say.
	if ps, err := s.Catalog.Load(); err == nil {
		attached := map[string]bool{}
		for _, p := range ps {
			attached[p.ID] = p.Attached
		}
		for i := range rows {
			rows[i].Attached = attached[rows[i].ID]
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": rows, "parts": CleanParts})
}

// CleanParts is the parts the page may ask for, in the order they are applied.
var CleanParts = []string{"processes", "claude", "hooks", "guidance", "ignore", "mcp", "index", "cache", "registry"}

type cleanRequest struct {
	Projects []string `json:"projects"`
	Parts    []string `json:"parts"`
}

// readCleanRequest reads and checks a request: known parts, and projects named
// by registry ID that the registry holds.
func (s *server) readCleanRequest(w http.ResponseWriter, r *http.Request) (ids, parts []string, ok bool) {
	var req cleanRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "the request is not the expected JSON: "+err.Error(), nil)
		return nil, nil, false
	}
	if len(req.Projects) == 0 || len(req.Parts) == 0 {
		writeErr(w, http.StatusBadRequest, "name at least one project and one part", nil)
		return nil, nil, false
	}
	known := map[string]bool{}
	for _, p := range CleanParts {
		known[p] = true
	}
	for _, p := range req.Parts {
		if !known[p] {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("unknown part %q; the parts are %s", p, strings.Join(CleanParts, ", ")), nil)
			return nil, nil, false
		}
	}
	reg, err := multirepo.LoadGlobalRegistry(s.Catalog.Home)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), nil)
		return nil, nil, false
	}
	have := map[string]bool{}
	for _, p := range reg.Projects {
		have[p.ID] = true
	}
	seen := map[string]bool{}
	for _, id := range req.Projects {
		if !have[id] {
			writeErr(w, http.StatusNotFound, "no registered project "+id, nil)
			return nil, nil, false
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	parts = append([]string(nil), req.Parts...)
	sort.Strings(parts)
	return ids, parts, true
}

func digestOf(ps []CleanProject) string {
	h := sha256.New()
	for _, p := range ps {
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00", p.ID, p.Path, p.Skipped)
		for _, a := range p.Actions {
			fmt.Fprintf(h, "%s\x00%s\x00", a.Part, a.Text)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *server) cleanPlan(w http.ResponseWriter, r *http.Request) {
	if !s.cleanOn(w) || !s.authorised(w, r) {
		return
	}
	ids, parts, ok := s.readCleanRequest(w, r)
	if !ok {
		return
	}
	projects, err := s.Cleaner.Run(ids, parts, true)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		writeErr(w, http.StatusInternalServerError, "make a plan id: "+err.Error(), nil)
		return
	}
	plan := CleanPlan{ID: hex.EncodeToString(raw[:]), Parts: parts, Projects: projects, Expires: time.Now().Add(planLife)}
	s.clean.mu.Lock()
	if s.clean.plans == nil {
		s.clean.plans = map[string]storedPlan{}
	}
	for id, p := range s.clean.plans { // expired plans are forgotten
		if time.Now().After(p.expires) {
			delete(s.clean.plans, id)
		}
	}
	s.clean.plans[plan.ID] = storedPlan{ids: ids, parts: parts, digest: digestOf(projects), expires: plan.Expires}
	s.clean.mu.Unlock()
	writeJSON(w, http.StatusOK, plan)
}

func (s *server) cleanApply(w http.ResponseWriter, r *http.Request) {
	if !s.cleanOn(w) || !s.authorised(w, r) {
		return
	}
	var req struct {
		PlanID string `json:"plan_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil || req.PlanID == "" {
		writeErr(w, http.StatusBadRequest, "name the plan to apply", nil)
		return
	}
	// One cleanup at a time: a second would race the first over the same files.
	if !s.clean.run.TryLock() {
		writeErr(w, http.StatusConflict, "another cleanup is running; wait for it to finish", nil)
		return
	}
	defer s.clean.run.Unlock()

	s.clean.mu.Lock()
	plan, found := s.clean.plans[req.PlanID]
	delete(s.clean.plans, req.PlanID) // a plan is applied once
	s.clean.mu.Unlock()
	if !found || time.Now().After(plan.expires) {
		writeErr(w, http.StatusGone, "that preview has expired; preview again", nil)
		return
	}
	// What would be done now must be what was shown.
	now, err := s.Cleaner.Run(plan.ids, plan.parts, true)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	if digestOf(now) != plan.digest {
		writeErr(w, http.StatusConflict, "the projects changed since the preview; preview again", nil)
		return
	}
	// Close what the hub holds open before its files go, and keep it closed
	// until they have gone: a page asking meanwhile would reopen the index
	// being deleted.
	holdCtx, cancel := context.WithTimeout(r.Context(), cleanHoldWait)
	defer cancel()
	for _, id := range plan.ids {
		unhold, err := s.Runtimes.Hold(holdCtx, id)
		if err != nil {
			writeErr(w, http.StatusConflict, fmt.Sprintf("%s is still being read; try again in a moment", id), nil)
			return
		}
		defer unhold()
	}
	done, err := s.Cleaner.Run(plan.ids, plan.parts, false)
	if err != nil && len(done) == 0 {
		writeErr(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	// A project the hub served and that no longer has an index or a registry
	// entry is detached, so the hub does not keep asking for it.
	if cleansIndex(plan.parts) {
		_ = multirepo.MutateHubState(r.Context(), s.Catalog.Home, func(st *multirepo.HubState) error {
			for _, id := range plan.ids {
				st.Detach(id)
			}
			return nil
		})
	}
	s.Live.Refresh()
	res := CleanResult{Parts: plan.parts, Projects: done}
	for _, p := range done {
		if p.Error != "" {
			res.Failed++
		}
	}
	writeJSON(w, http.StatusOK, res)
}

func cleansIndex(parts []string) bool {
	for _, p := range parts {
		if p == "index" || p == "registry" {
			return true
		}
	}
	return false
}
