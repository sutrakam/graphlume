package answercache

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// countingAPI answers every tool with how many times that tool has been asked,
// so a test can tell a computed answer from a remembered one.
type countingAPI struct {
	mu    sync.Mutex
	calls map[string]int
	delay time.Duration
	fail  map[string]bool
}

func newCountingAPI() *countingAPI {
	return &countingAPI{calls: map[string]int{}, fail: map[string]bool{}}
}

func (a *countingAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, APIPrefix+"/tools/")
	body, _ := io.ReadAll(r.Body)
	if a.delay > 0 {
		time.Sleep(a.delay)
	}
	a.mu.Lock()
	a.calls[name]++
	n := a.calls[name]
	fail := a.fail[name]
	a.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"tool": name, "text": fmt.Sprintf("%s call %d args %s", name, n, body), "is_error": fail,
	})
}

func (a *countingAPI) count(name string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls[name]
}

func call(t *testing.T, h http.Handler, tool, body string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tools/"+tool, strings.NewReader(body))
	req.Host = "127.0.0.1:7777"
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestCachedWrapsAnAPIWithoutThePage(t *testing.T) {
	api := newCountingAPI()
	life, stop := context.WithCancel(context.Background())
	defer stop()
	h := Cached(life, api, func(context.Context) string { return "r1" }, nil, [][2]string{{"overview", `{}`}})

	// The warm-up asks the opening questions on its own.
	deadline := time.Now().Add(5 * time.Second)
	for api.count("overview") == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := call(t, h, "overview", `{}`).Header().Get(CacheHeader); got != "hit" && got != "miss" {
		t.Fatalf("overview answered %q, want it from the cache", got)
	}
	first := call(t, h, "tables", `{"limit":5}`)
	second := call(t, h, "tables", `{ "limit": 5 }`)
	if second.Header().Get(CacheHeader) != "hit" || first.Body.String() != second.Body.String() {
		t.Fatalf("the calls were %q then %q (%s / %s), want a hit with the same body", first.Header().Get(CacheHeader), second.Header().Get(CacheHeader), first.Body.String(), second.Body.String())
	}
	if n := api.count("tables"); n != 1 {
		t.Fatalf("tables was computed %d times, want 1", n)
	}
	// upkeep reads the machine, not the index: kept for seconds, not by revision.
	call(t, h, "upkeep", `{}`)
	if got := call(t, h, "upkeep", `{}`).Header().Get(CacheHeader); got != "hit" || api.count("upkeep") != 1 {
		t.Fatalf("upkeep answered %q after %d computations, want a brief hit after 1", got, api.count("upkeep"))
	}
	if got := call(t, h, "upkeep", `{}`, "Cache-Control", "no-cache").Header().Get(CacheHeader); got != "miss" {
		t.Fatalf("upkeep with no-cache answered %q, want a fresh answer", got)
	}
	if plain := Cached(life, api, nil, nil, nil); plain != http.Handler(api) {
		t.Fatal("a nil revision must return the API unchanged")
	}
}

// rewarmRig is a cache whose revision a test moves by hand, with the rewarm
// timings shortened to milliseconds.
type rewarmRig struct {
	c   *answerCache
	api *countingAPI
	rev func(string)
}

func newRewarmRig(t *testing.T, quiet, idle time.Duration) *rewarmRig {
	t.Helper()
	api := newCountingAPI()
	var mu sync.Mutex
	cur := "r1"
	c := newAnswerCache(api, func(context.Context) string {
		mu.Lock()
		defer mu.Unlock()
		return cur
	})
	c.quiet, c.idleAfter, c.recentWindow = quiet, idle, time.Minute
	c.seeds = []warmCall{{Tool: "overview", Args: "{}"}}
	life, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	go c.watch(life, 5*time.Millisecond)
	return &rewarmRig{c: c, api: api, rev: func(v string) { mu.Lock(); cur = v; mu.Unlock() }}
}

func TestRewarmDebounced(t *testing.T) {
	r := newRewarmRig(t, 150*time.Millisecond, time.Minute)
	call(t, r.c, "tables", `{}`)
	base := r.api.count("tables")
	// The revision keeps moving: no re-ask while it does.
	end := time.Now().Add(400 * time.Millisecond)
	for i := 0; time.Now().Before(end); i++ {
		r.rev(fmt.Sprintf("r%d", i+2))
		r.c.currentRevision(context.Background())
		time.Sleep(30 * time.Millisecond)
	}
	if got := r.api.count("tables"); got != base {
		t.Fatalf("tables re-asked %d times while the revision kept moving, want 0", got-base)
	}
	// Once quiet, it is re-asked once.
	deadline := time.Now().Add(3 * time.Second)
	for r.api.count("tables") == base && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if r.api.count("tables") != base+1 {
		t.Fatalf("tables asked %d times after the quiet period, want %d", r.api.count("tables"), base+1)
	}
	if r.api.count("overview") == 0 {
		t.Fatal("the seed call was not re-asked")
	}
}

func TestRewarmSkipsIdleRuntime(t *testing.T) {
	r := newRewarmRig(t, 10*time.Millisecond, 80*time.Millisecond)
	call(t, r.c, "tables", `{}`)
	base := r.api.count("tables")
	time.Sleep(150 * time.Millisecond) // no page activity past idleAfter
	r.rev("r2")
	r.c.currentRevision(context.Background())
	time.Sleep(300 * time.Millisecond)
	if got := r.api.count("tables") + r.api.count("overview"); got != base {
		t.Fatalf("an idle runtime re-asked %d calls, want none", got-base)
	}
}

func TestRewarmOnlyRecentCalls(t *testing.T) {
	r := newRewarmRig(t, 10*time.Millisecond, time.Minute)
	r.c.recentWindow = 100 * time.Millisecond
	call(t, r.c, "tables", `{}`)
	time.Sleep(200 * time.Millisecond)
	call(t, r.c, "events", `{}`)
	baseT, baseE := r.api.count("tables"), r.api.count("events")
	r.rev("r2")
	r.c.currentRevision(context.Background())
	deadline := time.Now().Add(3 * time.Second)
	for r.api.count("events") == baseE && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if r.api.count("events") != baseE+1 || r.api.count("tables") != baseT {
		t.Fatalf("events %d->%d tables %d->%d, want only the recent call re-asked", baseE, r.api.count("events"), baseT, r.api.count("tables"))
	}
}

// Every page asks upkeep in its header, so many miss together when its brief
// answer expires; they must share one computation, not each take a report slot.
func TestBriefMissesShareOneComputation(t *testing.T) {
	api := newCountingAPI()
	api.delay = 100 * time.Millisecond
	life, stop := context.WithCancel(context.Background())
	defer stop()
	h := Cached(life, api, func(context.Context) string { return "r1" }, nil, nil)

	var wg sync.WaitGroup
	bodies := make([]string, 8)
	for i := range bodies {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			bodies[i] = call(t, h, "upkeep", `{}`).Body.String()
		}(i)
	}
	wg.Wait()
	if n := api.count("upkeep"); n != 1 {
		t.Fatalf("8 concurrent upkeep calls computed it %d times, want 1", n)
	}
	for i, b := range bodies {
		if b != bodies[0] || !strings.Contains(b, "upkeep call 1") {
			t.Fatalf("call %d answered %q, want the one computed answer %q", i, b, bodies[0])
		}
	}
}
