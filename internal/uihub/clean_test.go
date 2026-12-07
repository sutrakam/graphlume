package uihub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// fakeCleaner records what the hub asks of it.
type fakeCleaner struct {
	mu        sync.Mutex
	applied   [][]string // ids of each real run
	openAtRun []bool     // whether the project's runtime was still open when it ran
	// openedAtRun is the error of opening the project while it is cleaned:
	// a page request arriving mid-cleanup must not reopen the index.
	openedAtRun []error
	changed     bool // the plan differs from the first answer
	block       chan struct{}
	entered     chan struct{}
	rts         *Runtimes
	calls       int
}

func (f *fakeCleaner) Inventory() ([]CleanRow, error) {
	return []CleanRow{{ID: "alpha", Name: "alpha", Path: "/p/alpha", Present: []string{"index", "claude"}, IndexBytes: 2}}, nil
}

func (f *fakeCleaner) Run(ids, parts []string, dryRun bool) ([]CleanProject, error) {
	f.mu.Lock()
	f.calls++
	n := f.calls
	f.mu.Unlock()
	if !dryRun {
		if f.entered != nil {
			f.entered <- struct{}{}
		}
		if f.block != nil {
			<-f.block
		}
		f.mu.Lock()
		f.applied = append(f.applied, append([]string(nil), ids...))
		if f.rts != nil {
			f.openAtRun = append(f.openAtRun, f.rts.Open(ids[0]))
			_, release, err := f.rts.Acquire(context.Background(), Project{ID: ids[0]}, "")
			if err == nil {
				release()
			}
			f.openedAtRun = append(f.openedAtRun, err)
		}
		f.mu.Unlock()
	}
	var out []CleanProject
	for _, id := range ids {
		text := "Removed .graphlume directory"
		if f.changed && n > 1 {
			text = "Removed something else"
		}
		out = append(out, CleanProject{ID: id, Name: id, Path: "/p/" + id, Actions: []CleanItem{{Part: "index", Text: text}}})
	}
	return out, nil
}

type cleanHub struct {
	*hubFixture
	fc *fakeCleaner
}

func newCleanHub(t *testing.T, withCleaner bool) *cleanHub {
	t.Helper()
	cat, ids := fixture(t)
	f := newFakeBuilds()
	f.h = func(string) http.Handler { return http.NotFoundHandler() }
	rts := NewRuntimes(context.Background(), f.build, Config{Max: 4, Idle: time.Hour})
	live := NewLive(cat, rts.Retire)
	fc := &fakeCleaner{rts: rts}
	opts := Options{Catalog: cat, Live: live, Runtimes: rts, HomeProject: ids.indexed, Version: "test", Token: "t0k3n",
		Addr: func() string { return "127.0.0.1:0" }}
	if withCleaner {
		opts.Cleaner = fc
	}
	srv := httptest.NewServer(Handler(opts))
	t.Cleanup(srv.Close)
	return &cleanHub{hubFixture: &hubFixture{srv: srv, cat: cat, ids: ids, f: f, rts: rts, token: "t0k3n"}, fc: fc}
}

func (h *cleanHub) post(t *testing.T, path string, body any, token string) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+path, bytes.NewReader(b))
	if token != "" {
		req.Header.Set(HubAuthHeader, token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out
}

func (h *cleanHub) plan(t *testing.T, ids ...string) string {
	t.Helper()
	code, body := h.post(t, "/api/v1/hub/clean/plan", map[string]any{"projects": ids, "parts": []string{"index", "claude"}}, h.token)
	if code != 200 {
		t.Fatalf("plan answered %d: %v", code, body)
	}
	return body["plan_id"].(string)
}

func TestCleanRoutesAreOffWithoutACleaner(t *testing.T) {
	h := newCleanHub(t, false)
	if code, _ := h.do(t, http.MethodGet, "/api/v1/hub/clean", nil); code != http.StatusNotFound {
		t.Errorf("inventory answered %d, want 404", code)
	}
	if code, _ := h.post(t, "/api/v1/hub/clean/plan", map[string]any{"projects": []string{"alpha"}, "parts": []string{"index"}}, h.token); code != http.StatusNotFound {
		t.Errorf("plan answered %d, want 404", code)
	}
}

func TestCleanPlanAndApplyNeedTheToken(t *testing.T) {
	h := newCleanHub(t, true)
	body := map[string]any{"projects": []string{"alpha"}, "parts": []string{"index"}}
	for _, tok := range []string{"", "wrong"} {
		if code, _ := h.post(t, "/api/v1/hub/clean/plan", body, tok); code != http.StatusForbidden {
			t.Errorf("plan with token %q answered %d, want 403", tok, code)
		}
		if code, _ := h.post(t, "/api/v1/hub/clean/apply", map[string]any{"plan_id": "x"}, tok); code != http.StatusForbidden {
			t.Errorf("apply with token %q answered %d, want 403", tok, code)
		}
	}
	if len(h.fc.applied) != 0 {
		t.Error("something was cleaned without a token")
	}
}

func TestCleanNamesProjectsOnlyByRegistryID(t *testing.T) {
	h := newCleanHub(t, true)
	for _, bad := range []string{"/etc", "../alpha", "no-such-project", ""} {
		code, _ := h.post(t, "/api/v1/hub/clean/plan", map[string]any{"projects": []string{bad}, "parts": []string{"index"}}, h.token)
		if code != http.StatusNotFound && code != http.StatusBadRequest {
			t.Errorf("project %q answered %d, want 404 or 400", bad, code)
		}
	}
	if code, _ := h.post(t, "/api/v1/hub/clean/plan", map[string]any{"projects": []string{"alpha"}, "parts": []string{"everything"}}, h.token); code != http.StatusBadRequest {
		t.Errorf("an unknown part answered %d, want 400", code)
	}
	if code, _ := h.post(t, "/api/v1/hub/clean/plan", map[string]any{"projects": []string{"alpha"}, "parts": []string{"index"}, "extra": 1}, h.token); code != http.StatusBadRequest {
		t.Errorf("an unknown field answered %d, want 400", code)
	}
}

func TestCleanApplyDoesExactlyThePreviewOnce(t *testing.T) {
	h := newCleanHub(t, true)
	// The hub holds alpha's index open; it must be closed before files go.
	_, release, err := h.rts.Acquire(context.Background(), Project{ID: "alpha", Path: "/p/alpha"}, "/p/alpha/.graphlume/index.db")
	if err != nil {
		t.Fatal(err)
	}
	release()
	if !h.rts.Open("alpha") {
		t.Fatal("the fixture did not leave alpha's runtime open")
	}
	id := h.plan(t, "alpha")
	if len(h.fc.applied) != 0 {
		t.Fatal("a preview applied something")
	}
	code, res := h.post(t, "/api/v1/hub/clean/apply", map[string]any{"plan_id": id}, h.token)
	if code != 200 {
		t.Fatalf("apply answered %d: %v", code, res)
	}
	if len(h.fc.applied) != 1 || h.fc.applied[0][0] != "alpha" {
		t.Errorf("applied %v, want one run on alpha", h.fc.applied)
	}
	if len(h.fc.openAtRun) != 1 || h.fc.openAtRun[0] {
		t.Errorf("alpha's runtime open at the time of the run: %v; it must be closed first", h.fc.openAtRun)
	}
	if len(h.fc.openedAtRun) != 1 || !errors.Is(h.fc.openedAtRun[0], ErrHeld) {
		t.Errorf("opening alpha during its cleanup: %v; want ErrHeld", h.fc.openedAtRun)
	}
	if _, release, err := h.rts.Acquire(context.Background(), Project{ID: "alpha"}, ""); err != nil {
		t.Errorf("alpha cannot be opened after its cleanup: %v", err)
	} else {
		release()
	}
	if code, _ := h.post(t, "/api/v1/hub/clean/apply", map[string]any{"plan_id": id}, h.token); code != http.StatusGone {
		t.Errorf("applying the same plan twice answered %d, want 410", code)
	}
}

func TestCleanApplyRefusesAPlanThatNoLongerMatches(t *testing.T) {
	h := newCleanHub(t, true)
	id := h.plan(t, "alpha")
	h.fc.changed = true // the project changed between preview and apply
	if code, _ := h.post(t, "/api/v1/hub/clean/apply", map[string]any{"plan_id": id}, h.token); code != http.StatusConflict {
		t.Errorf("apply answered %d, want 409", code)
	}
	if len(h.fc.applied) != 0 {
		t.Error("a plan that no longer matched was applied")
	}
}

func TestCleanApplyRefusesAnExpiredOrUnknownPlan(t *testing.T) {
	h := newCleanHub(t, true)
	if code, _ := h.post(t, "/api/v1/hub/clean/apply", map[string]any{"plan_id": "unknown"}, h.token); code != http.StatusGone {
		t.Errorf("an unknown plan answered %d, want 410", code)
	}
	old := planLife
	planLife = -time.Second
	defer func() { planLife = old }()
	id := h.plan(t, "alpha")
	if code, _ := h.post(t, "/api/v1/hub/clean/apply", map[string]any{"plan_id": id}, h.token); code != http.StatusGone {
		t.Errorf("an expired plan answered %d, want 410", code)
	}
}

func TestCleanRunsOneAtATime(t *testing.T) {
	h := newCleanHub(t, true)
	a, b := h.plan(t, "alpha"), h.plan(t, "alpha")
	h.fc.block, h.fc.entered = make(chan struct{}), make(chan struct{}, 4)
	done := make(chan int, 1)
	go func() {
		code, _ := h.post(t, "/api/v1/hub/clean/apply", map[string]any{"plan_id": a}, h.token)
		done <- code
	}()
	<-h.fc.entered // the first apply is inside the cleaner
	if code, _ := h.post(t, "/api/v1/hub/clean/apply", map[string]any{"plan_id": b}, h.token); code != http.StatusConflict {
		t.Errorf("a second apply during a cleanup answered %d, want 409", code)
	}
	close(h.fc.block)
	if code := <-done; code != 200 {
		t.Errorf("the first apply answered %d", code)
	}
}

func TestCleanInventoryListsWhatIsHeld(t *testing.T) {
	h := newCleanHub(t, true)
	code, body := h.do(t, http.MethodGet, "/api/v1/hub/clean", nil)
	if code != 200 || !bytes.Contains([]byte(body), []byte(`"present":["index","claude"]`)) || !bytes.Contains([]byte(body), []byte(`"parts"`)) {
		t.Errorf("inventory answered %d: %s", code, body)
	}
}
