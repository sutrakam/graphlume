package uihub

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

// searchHub registers n indexed, attached projects p0…p(n-1) whose search
// tool answers with items from hits, and serves a hub over them.
func searchHub(t *testing.T, n int, hits func(id string) []map[string]any, during func()) (*hubFixture, *atomic.Int32) {
	t.Helper()
	return searchHubAnswers(t, n, func(id string, w http.ResponseWriter) {
		writeJSON(w, http.StatusOK, map[string]any{"tool": "search", "result": map[string]any{"items": hits(id)}})
	}, during)
}

// searchHubAnswers is searchHub with each project's whole answer written by
// answer, for projects that refuse, fail or frame their answer.
func searchHubAnswers(t *testing.T, n int, answer func(id string, w http.ResponseWriter), during func()) (*hubFixture, *atomic.Int32) {
	t.Helper()
	return searchHubKeeping(t, n, max(n, 4), answer, during)
}

// searchHubKeeping is searchHubAnswers with a hub that keeps at most keep
// runtimes open.
func searchHubKeeping(t *testing.T, n, keep int, answer func(id string, w http.ResponseWriter), during func()) (*hubFixture, *atomic.Int32) {
	t.Helper()
	home, base := t.TempDir(), t.TempDir()
	ctx := context.Background()
	for i := range n {
		name := fmt.Sprintf("p%d", i)
		root := filepath.Join(base, name)
		if err := os.MkdirAll(filepath.Join(root, ".graphlume"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := writeFile(testIndexPath(root)); err != nil {
			t.Fatal(err)
		}
		if err := multirepo.RegisterProject(ctx, home, multirepo.ProjectEntry{Name: name, RootPath: root}); err != nil {
			t.Fatal(err)
		}
		if err := multirepo.MutateHubState(ctx, home, func(s *multirepo.HubState) error { s.Attach(name); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	cat := Catalog{Home: home, IndexPath: testIndexPath}
	var inFlight, peak atomic.Int32
	f := newFakeBuilds()
	f.h = func(id string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/api/v1/tools/search" {
				http.NotFound(w, r)
				return
			}
			var args map[string]any
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &args)
			if args["query"] != "parse" {
				http.Error(w, "query not passed", http.StatusBadRequest)
				return
			}
			now := inFlight.Add(1)
			for {
				p := peak.Load()
				if now <= p || peak.CompareAndSwap(p, now) {
					break
				}
			}
			if during != nil {
				during()
			}
			inFlight.Add(-1)
			answer(id, w)
		})
	}
	rts := NewRuntimes(context.Background(), f.build, Config{Max: keep, Idle: time.Hour})
	live := NewLive(cat, rts.Retire)
	h := Handler(Options{Catalog: cat, Live: live, Runtimes: rts, Version: "test", Token: "t0k3n"})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &hubFixture{srv: srv, cat: cat, f: f, rts: rts, token: "t0k3n"}, &peak
}

type hubSearchAnswer struct {
	Query string `json:"query"`
	Items []struct {
		Project string  `json:"project"`
		Path    string  `json:"path"`
		Rank    int     `json:"rank"`
		Score   float64 `json:"score"`
	} `json:"items"`
	Projects []struct {
		Project         string   `json:"project"`
		Count           int      `json:"count"`
		Code            string   `json:"code"`
		Error           string   `json:"error"`
		Truncated       bool     `json:"truncated"`
		TruncatedReason string   `json:"truncated_reason"`
		IndexStatus     string   `json:"index_status"`
		Notes           []string `json:"notes"`
	} `json:"projects"`
	Truncated bool `json:"truncated"`
}

func TestHubSearchMergesProjects(t *testing.T) {
	t.Parallel()
	hits := func(id string) []map[string]any {
		var out []map[string]any
		for i := range 3 {
			out = append(out, map[string]any{"kind": "file", "path": fmt.Sprintf("%s/f%d.go", id, i)})
		}
		return out
	}
	h, _ := searchHub(t, 2, hits, nil)

	code, body := h.do(t, http.MethodGet, "/api/v1/hub/search?q=parse&limit=4", nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	var a hubSearchAnswer
	if err := json.Unmarshal([]byte(body), &a); err != nil {
		t.Fatal(err)
	}
	if a.Query != "parse" || len(a.Projects) != 2 {
		t.Fatalf("query/projects: %s", body)
	}
	for _, p := range a.Projects {
		if p.Count != 3 || p.Code != "" {
			t.Errorf("project %+v", p)
		}
	}
	// Reciprocal rank fusion with k=60: each project's first hit outranks
	// either project's second, so the two lists interleave.
	want := []string{"p0/f0.go", "p1/f0.go", "p0/f1.go", "p1/f1.go"}
	if len(a.Items) != len(want) {
		t.Fatalf("items: %s", body)
	}
	for i, it := range a.Items {
		if it.Path != want[i] || it.Project != it.Path[:2] {
			t.Errorf("item %d = %+v, want %s", i, it, want[i])
		}
	}
	if s := a.Items[0].Score; s < 1.0/61-1e-9 || s > 1.0/61+1e-9 {
		t.Errorf("first score %v, want 1/61", s)
	}

	// Without a session the hub answers nothing.
	req, _ := http.NewRequest(http.MethodGet, h.srv.URL+"/api/v1/hub/search?q=parse", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("no session: %d", res.StatusCode)
	}
	if code, _ := h.do(t, http.MethodGet, "/api/v1/hub/search?q=", nil); code != http.StatusBadRequest {
		t.Errorf("empty query: %d", code)
	}
}

func TestHubSearchFansOutAtMostSixAtATime(t *testing.T) {
	t.Parallel()
	gate := make(chan struct{})
	var once sync.Once
	h, peak := searchHub(t, 10, func(id string) []map[string]any {
		return []map[string]any{{"path": id + "/a.go"}}
	}, func() {
		once.Do(func() { time.AfterFunc(200*time.Millisecond, func() { close(gate) }) })
		<-gate
	})
	code, body := h.do(t, http.MethodGet, "/api/v1/hub/search?q=parse", nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	var a hubSearchAnswer
	if err := json.Unmarshal([]byte(body), &a); err != nil {
		t.Fatal(err)
	}
	if len(a.Items) != 10 {
		t.Errorf("items %d: %s", len(a.Items), body)
	}
	// Ten projects are held at the gate together, so the fan-out fills to
	// its cap and no further.
	if p := peak.Load(); p != hubSearchFanOut {
		t.Errorf("peak concurrency %d, want %d", p, hubSearchFanOut)
	}
}

func searchAnswer(t *testing.T, h *hubFixture, path string) hubSearchAnswer {
	t.Helper()
	code, body := h.do(t, http.MethodGet, path, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	var a hubSearchAnswer
	if err := json.Unmarshal([]byte(body), &a); err != nil {
		t.Fatal(err)
	}
	return a
}

// A project that refuses is named in projects with its own code, nested as
// the tool endpoint sends it, and never reads as a project with no matches;
// the others still answer.
func TestHubSearchNamesARefusingProject(t *testing.T) {
	t.Parallel()
	h, _ := searchHubAnswers(t, 4, func(id string, w http.ResponseWriter) {
		switch id {
		case "p0":
			writeJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": "unknown_tool", "message": "search is not in this profile"}})
		case "p1":
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "it broke"})
		case "p2":
			writeJSON(w, http.StatusConflict, map[string]any{"error": "no index", "code": "no_index"})
		default:
			writeJSON(w, http.StatusOK, map[string]any{"tool": "search", "result": map[string]any{"items": []map[string]any{{"path": id + "/a.go"}}}})
		}
	}, nil)
	a := searchAnswer(t, h, "/api/v1/hub/search?q=parse")
	want := map[string]string{"p0": "unknown_tool", "p1": "http_500", "p2": "no_index", "p3": ""}
	if len(a.Projects) != len(want) {
		t.Fatalf("projects %+v", a.Projects)
	}
	for _, p := range a.Projects {
		if p.Code != want[p.Project] {
			t.Errorf("%s code %q, want %q", p.Project, p.Code, want[p.Project])
		}
		if p.Code != "" && p.Error == "" {
			t.Errorf("%s refused without a message", p.Project)
		}
	}
	if len(a.Items) != 1 || a.Items[0].Project != "p3" {
		t.Errorf("items %+v", a.Items)
	}
}

// A project that panics after it began its answer fails on its own: the hub
// stays up and names it with code internal.
func TestHubSearchSurvivesAPanickingProject(t *testing.T) {
	t.Parallel()
	h, _ := searchHubAnswers(t, 2, func(id string, w http.ResponseWriter) {
		if id == "p0" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"tool":`))
			panic("boom")
		}
		writeJSON(w, http.StatusOK, map[string]any{"tool": "search", "result": map[string]any{"items": []map[string]any{{"path": id + "/a.go"}}}})
	}, nil)
	a := searchAnswer(t, h, "/api/v1/hub/search?q=parse")
	for _, p := range a.Projects {
		switch p.Project {
		case "p0":
			if p.Code != "internal" {
				t.Errorf("p0 %+v, want code internal", p)
			}
		case "p1":
			if p.Code != "" || p.Count != 1 {
				t.Errorf("p1 %+v", p)
			}
		}
	}
}

// A project's own framing is kept: a project that stopped at the limit makes
// the merged answer truncated, and its index status and notes are carried.
func TestHubSearchKeepsEachProjectsFraming(t *testing.T) {
	t.Parallel()
	h, _ := searchHubAnswers(t, 1, func(id string, w http.ResponseWriter) {
		var items []map[string]any
		for i := range 2 {
			items = append(items, map[string]any{"path": fmt.Sprintf("%s/f%d.go", id, i)})
		}
		writeJSON(w, http.StatusOK, map[string]any{"tool": "search", "result": map[string]any{
			"items": items, "truncated": true, "truncated_reason": "limit", "index_status": "stale", "notes": []string{"3 files skipped"},
		}})
	}, nil)
	a := searchAnswer(t, h, "/api/v1/hub/search?q=parse&limit=2")
	if !a.Truncated {
		t.Errorf("a project stopped at the limit but the answer is not truncated")
	}
	if len(a.Projects) != 1 {
		t.Fatalf("projects %+v", a.Projects)
	}
	p := a.Projects[0]
	if !p.Truncated || p.TruncatedReason != "limit" || p.IndexStatus != "stale" || len(p.Notes) != 1 {
		t.Errorf("project framing lost: %+v", p)
	}
}

// With more attached projects than the hub keeps open, a hub search asks the
// open ones first and no more than fit, so it never closes a runtime to open
// another: the projects it skipped are named, and the answer is truncated.
func TestHubSearchAsksNoMoreProjectsThanStayOpen(t *testing.T) {
	t.Parallel()
	h, _ := searchHubKeeping(t, 5, 2, func(id string, w http.ResponseWriter) {
		writeJSON(w, http.StatusOK, map[string]any{"tool": "search", "result": map[string]any{
			"items": []map[string]any{{"path": id + "/a.go"}}}})
	}, nil)
	// p3 is open before the search.
	h.do(t, http.MethodGet, "/p/p3/api/v1/nothing", nil)
	a := searchAnswer(t, h, "/api/v1/hub/search?q=parse")
	asked := map[string]bool{}
	skipped := 0
	for _, p := range a.Projects {
		switch {
		case p.Count == 1:
			asked[p.Project] = true
		case p.Code == "not_searched":
			skipped++
		default:
			t.Errorf("project %+v", p)
		}
	}
	if len(asked) != 2 || !asked["p3"] || skipped != 3 {
		t.Errorf("asked %v, skipped %d; want p3 and one more, three skipped", asked, skipped)
	}
	if !a.Truncated {
		t.Error("an answer that skipped projects is not truncated")
	}
	before := 0
	for i := range 5 {
		b, _ := h.f.counts(fmt.Sprintf("p%d", i))
		before += b
	}
	searchAnswer(t, h, "/api/v1/hub/search?q=parse")
	after := 0
	for i := range 5 {
		b, closed := h.f.counts(fmt.Sprintf("p%d", i))
		after += b
		if closed != 0 {
			t.Errorf("p%d was closed %d time(s) by a search", i, closed)
		}
	}
	if after != before {
		t.Errorf("a repeated search built %d runtime(s)", after-before)
	}
}
