package studio

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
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

func TestAnswerCacheKeepsAnswersPerRevision(t *testing.T) {
	api := newCountingAPI()
	var rev atomic.Value
	rev.Store("r1")
	h := Handler(api, Options{Revision: func(context.Context) string { return rev.Load().(string) }})

	first := call(t, h, "coverage", `{"b":1,"a":2}`)
	if first.Code != 200 || first.Header().Get(CacheHeader) != "miss" {
		t.Fatalf("first call: %d %q", first.Code, first.Header().Get(CacheHeader))
	}
	// Same arguments in another order and spacing: the same question.
	again := call(t, h, "coverage", `{ "a": 2, "b": 1 }`)
	if again.Header().Get(CacheHeader) != "hit" || again.Body.String() != first.Body.String() {
		t.Fatalf("second call: %q %s", again.Header().Get(CacheHeader), again.Body.String())
	}
	if api.count("coverage") != 1 {
		t.Fatalf("coverage computed %d times, want 1", api.count("coverage"))
	}
	if got := again.Header().Get(RevisionHeader); got == "" || got == "r1" {
		t.Errorf("revision header %q: want an opaque token", got)
	}

	// The index moves: never an answer from before it.
	rev.Store("r2")
	moved := call(t, h, "coverage", `{"a":2,"b":1}`)
	if moved.Header().Get(CacheHeader) != "miss" || api.count("coverage") != 2 {
		t.Fatalf("after a re-index: %q, computed %d times", moved.Header().Get(CacheHeader), api.count("coverage"))
	}
	if moved.Header().Get(RevisionHeader) == first.Header().Get(RevisionHeader) {
		t.Error("the revision header did not change with the revision")
	}

	// no-cache asks again and keeps the new answer.
	call(t, h, "coverage", `{"a":2,"b":1}`, "Cache-Control", "no-cache")
	if api.count("coverage") != 3 {
		t.Fatalf("no-cache: computed %d times, want 3", api.count("coverage"))
	}
}

func TestAnswerCacheLeavesOtherCallsAlone(t *testing.T) {
	api := newCountingAPI()
	api.fail["deadcode"] = true
	h := Handler(api, Options{Revision: func(context.Context) string { return "r1" }})

	for range 2 {
		if rec := call(t, h, "changes", `{}`); rec.Header().Get(CacheHeader) != "bypass" {
			t.Fatalf("changes reads the working tree and must not be kept: %q", rec.Header().Get(CacheHeader))
		}
		call(t, h, "deadcode", `{}`)
		call(t, h, "coverage", `not json`)
	}
	if api.count("changes") != 2 {
		t.Errorf("changes computed %d times, want 2", api.count("changes"))
	}
	if api.count("deadcode") != 2 {
		t.Errorf("a tool error was kept: deadcode computed %d times, want 2", api.count("deadcode"))
	}
	if api.count("coverage") != 2 {
		t.Errorf("a body that is not a JSON object was kept: computed %d times, want 2", api.count("coverage"))
	}

	// No revision known: nothing is kept.
	unknown := Handler(api, Options{Revision: func(context.Context) string { return "" }})
	call(t, unknown, "overview", `{}`)
	call(t, unknown, "overview", `{}`)
	if api.count("overview") != 2 {
		t.Errorf("without a revision overview was computed %d times, want 2", api.count("overview"))
	}

	// Without Revision the cache is off and the API is reached directly.
	plain := Handler(api, Options{})
	if rec := call(t, plain, "overview", `{}`); rec.Header().Get(CacheHeader) != "" {
		t.Errorf("no cache configured, yet the header says %q", rec.Header().Get(CacheHeader))
	}
}

func TestAnswerCacheSharesOneComputationAndOutlivesTheCaller(t *testing.T) {
	api := newCountingAPI()
	api.delay = 50 * time.Millisecond
	h := Handler(api, Options{Revision: func(context.Context) string { return "r1" }})

	// A caller that leaves at once: the answer is still computed and kept.
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tools/hotspots", strings.NewReader(`{}`)).WithContext(ctx)
	req.Host = "127.0.0.1:7777"
	cancel()
	h.ServeHTTP(httptest.NewRecorder(), req)

	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			call(t, h, "hotspots", `{}`)
		}()
	}
	wg.Wait()
	if n := api.count("hotspots"); n != 1 {
		t.Fatalf("hotspots computed %d times for six callers, want 1", n)
	}
}

func TestRevisionRoute(t *testing.T) {
	h := Handler(newCountingAPI(), Options{Revision: func(context.Context) string { return "r1" }})
	rec := do(t, h, "GET", "/api/v1/studio/revision", nil)
	var got map[string]string
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got["revision"] == "" {
		t.Fatalf("revision route: %d %s", rec.Code, rec.Body.String())
	}
	if want := revisionToken("r1"); got["revision"] != want {
		t.Errorf("revision %q, want %q", got["revision"], want)
	}
	if rec := do(t, h, "POST", "/api/v1/studio/revision", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST revision: %d, want 405", rec.Code)
	}
	off := Handler(newCountingAPI(), Options{})
	rec = do(t, off, "GET", "/api/v1/studio/revision", nil)
	if !strings.Contains(rec.Body.String(), `"revision":""`) {
		t.Errorf("a server without a cache reports %s", rec.Body.String())
	}
}

func TestWarmUpFillsTheCacheWithoutAnyone(t *testing.T) {
	api := newCountingAPI()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	before := make(chan struct{})
	h := Handler(api, Options{
		Revision:    func(context.Context) string { return "r1" },
		WarmContext: ctx,
		BeforeWarm:  func(context.Context) { close(before) },
		OnWarm:      func(_ time.Duration, n int) { done <- n },
	})
	select {
	case n := <-done:
		if n < len(seedCalls) {
			t.Errorf("warm-up asked %d calls, want at least the %d seeds", n, len(seedCalls))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the warm-up did not finish")
	}
	<-before
	if rec := call(t, h, "overview", `{}`); rec.Header().Get(CacheHeader) != "hit" {
		t.Errorf("overview after the warm-up: %q, want hit", rec.Header().Get(CacheHeader))
	}
	if rec := call(t, h, "deadcode", `{"min_certainty":"possible","limit":10}`); rec.Header().Get(CacheHeader) != "hit" {
		t.Errorf("Health's deadcode call after the warm-up: %q, want hit", rec.Header().Get(CacheHeader))
	}
}

func TestTourFollowUpsAskEachStepsSource(t *testing.T) {
	c := newAnswerCache(newCountingAPI(), func(context.Context) string { return "r1" })
	c.currentRevision(context.Background())
	c.entries[anonymous+"\x00tour\x00{}"] = &cachedAnswer{status: 200, body: []byte(
		`{"result":{"stops":[{"entry":"login","where":"api/auth.py:117"},{"entry":"main","where":"cmd/main.go"}]}}`)}
	got := c.tourFollowUps()
	want := []warmCall{
		{"definition", `{"line":117,"name":"login","path":"api/auth.py"}`},
		{"definition", `{"name":"main","path":"cmd/main.go"}`},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("follow-ups %v, want %v", got, want)
	}
}

func TestCanonicalArgsKeepsOneSpelling(t *testing.T) {
	for in, want := range map[string]string{
		``:                              `{}`,
		` {"b": 1, "a": "x < y && z"} `: `{"a":"x < y && z","b":1}`,
		`{"n": 10.50}`:                  `{"n":10.50}`,
	} {
		got, ok := canonicalArgs([]byte(in))
		if !ok || got != want {
			t.Errorf("canonicalArgs(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, bad := range []string{`[1]`, `null`, `{"a":1} {}`, `nope`} {
		if _, ok := canonicalArgs([]byte(bad)); ok {
			t.Errorf("canonicalArgs(%q) accepted a body that is not one JSON object", bad)
		}
	}
}

// A cached answer passes the same guard as a computed one.
func TestCachedAnswersStillPassTheGuard(t *testing.T) {
	api := newCountingAPI()
	h := Handler(api, Options{Revision: func(context.Context) string { return "r1" }})
	call(t, h, "coverage", `{}`) // warm the entry
	if rec := call(t, h, "coverage", `{}`); rec.Header().Get(CacheHeader) != "hit" {
		t.Fatalf("not warm: %q", rec.Header().Get(CacheHeader))
	}
	for name, hdr := range map[string]map[string]string{
		"foreign host":      {"Host": "evil.example:7777"},
		"cross origin":      {"Origin": "http://evil.example"},
		"cross-site fetch":  {"Sec-Fetch-Site": "cross-site"},
		"rebinding by name": {"Host": "attacker.test"},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/tools/coverage", strings.NewReader(`{}`))
		req.Host = "127.0.0.1:7777"
		for k, v := range hdr {
			if k == "Host" {
				req.Host = v
			} else {
				req.Header.Set(k, v)
			}
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "coverage call") {
			t.Errorf("%s: %d %q, want 403 and no answer", name, rec.Code, rec.Body.String())
		}
	}
	if api.count("coverage") != 1 {
		t.Errorf("coverage computed %d times, want 1", api.count("coverage"))
	}
}

// A request made as someone never reads or fills the cache.
func TestCredentialedRequestsBypassTheCache(t *testing.T) {
	api := newCountingAPI()
	h := Handler(api, Options{Revision: func(context.Context) string { return "r1" }})
	call(t, h, "coverage", `{}`)
	for _, hdr := range [][]string{
		{"Authorization", "Bearer x"}, {"Cookie", "s=1"}, {SessionHeader, "t"}, {"X-Api-Key", "k"},
	} {
		if rec := call(t, h, "coverage", `{}`, hdr...); rec.Header().Get(CacheHeader) != "bypass" {
			t.Errorf("%s: %q, want bypass", hdr[0], rec.Header().Get(CacheHeader))
		}
	}
	if api.count("coverage") != 5 {
		t.Errorf("coverage computed %d times, want 5 (1 anonymous + 4 credentialed)", api.count("coverage"))
	}
}

// The cache refuses to wrap an API that authorises per caller.
func TestTheCacheRefusesAPerCallerAPI(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("Handler built an answer cache over an API that authorises per caller")
		}
	}()
	Handler(newCountingAPI(), Options{Revision: func(context.Context) string { return "r1" }, PerCallerAuth: true})
}

// Cached is the cache without Studio's page: the UI hub wraps each project's
// API with it. A tool call is remembered, any other path is forwarded, and a
// nil revision leaves the API as it was.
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
