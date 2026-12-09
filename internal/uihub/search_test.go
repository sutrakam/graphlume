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
			writeJSON(w, http.StatusOK, map[string]any{"tool": "search", "result": map[string]any{"items": hits(id)}})
		})
	}
	rts := NewRuntimes(context.Background(), f.build, Config{Max: 4, Idle: time.Hour})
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
		Project string `json:"project"`
		Count   int    `json:"count"`
		Code    string `json:"code"`
	} `json:"projects"`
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
	if p := peak.Load(); p > hubSearchFanOut || p < 2 {
		t.Errorf("peak concurrency %d, want 2..%d", p, hubSearchFanOut)
	}
}
