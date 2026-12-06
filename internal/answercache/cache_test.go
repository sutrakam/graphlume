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
