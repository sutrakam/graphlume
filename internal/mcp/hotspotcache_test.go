package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/hotspots"
)

// gatedHistory is a git log that takes as long as the test says: each call
// waits for a token on gate before answering, and counts itself.
type gatedHistory struct {
	commits fixedHistory
	gate    chan struct{}
	calls   atomic.Int32
}

func (g *gatedHistory) Commits(ctx context.Context, limit int) ([]hotspots.Commit, error) {
	g.calls.Add(1)
	select {
	case <-g.gate:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return g.commits.Commits(ctx, limit)
}

// waitForHotspots blocks until no ranking is in flight in the server's cache.
func waitForHotspots(t *testing.T, c *hotspotCache) {
	t.Helper()
	c.mu.Lock()
	var flights []*hotspotFlight
	for _, f := range c.entries {
		flights = append(flights, f)
	}
	c.mu.Unlock()
	for _, f := range flights {
		select {
		case <-f.done:
		case <-time.After(30 * time.Second):
			t.Fatal("the hotspot ranking never finished")
		}
	}
}

// context carries hotspot advisories on every call without waiting on git log
// for them. HEAD is read from the files (PATH is empty, so no git executable
// can be asked). A ranking that is not ready within the soft wait leaves the
// answer without hotspots and says so; it goes on in the background, once
// however many calls arrive meanwhile, and the next call answers from the
// cache. Moving HEAD ranks again.
func TestContextHotspotCacheHitAndSoftTimeout(t *testing.T) {
	t.Setenv("PATH", "")
	hist := &gatedHistory{gate: make(chan struct{}), commits: fixedHistory{
		{SHA: "a", When: 1_700_000_000, Paths: []string{"svc/flow.go", "svc/store.go"}},
		{SHA: "b", When: 1_700_100_000, Paths: []string{"svc/flow.go", "svc/store.go"}},
		{SHA: "c", When: 1_700_200_000, Paths: []string{"svc/flow.go", "svc/store.go"}},
	}}
	fs := newFullServer(t, seedScope, withHistory(hist))
	root := fs.srv.deps.Config.RepoRoot
	setHead := func(sha string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(root, ".git"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte(sha+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	setHead("a2dbf38767bd469088e94ee97a761b92deddefc8")

	task := map[string]any{"task": "change how entry calls middle"}
	ask := func() Response {
		t.Helper()
		res := callTool(t, fs.sess, "context", task)
		if res.IsError {
			t.Fatalf("context failed:\n%s", resultText(res))
		}
		return structured(t, res.StructuredContent)
	}
	const pending = "still being computed"
	withoutHotspots := func(r Response, when string) {
		t.Helper()
		if r.Stable != nil && len(r.Stable.Hotspots) > 0 {
			t.Fatalf("%s: hotspots before the ranking finished: %v", when, r.Stable.Hotspots)
		}
		if !strings.Contains(strings.Join(r.Notes, "\n"), pending) {
			t.Fatalf("%s: the answer does not say hotspots were left out:\n%v", when, r.Notes)
		}
	}
	withHotspots := func(r Response, when string) {
		t.Helper()
		if r.Stable == nil || len(r.Stable.Hotspots) == 0 ||
			!strings.HasPrefix(r.Stable.Hotspots[0], "hotspot: svc/flow.go changed in 3 of the last 3 commit(s), rank 1") {
			t.Fatalf("%s: no hotspot advisory from the cache: %+v\n%v", when, r.Stable, r.Notes)
		}
		if strings.Contains(strings.Join(r.Notes, "\n"), pending) {
			t.Fatalf("%s: a cached answer says hotspots are still being computed", when)
		}
	}

	// git log is held, so this call can only have returned by giving up
	// on the ranking after the soft wait.
	withoutHotspots(ask(), "first call")

	// Calls arriving while the ranking runs share it.
	var wg sync.WaitGroup
	results := make([]Response, 3)
	for i := range results {
		wg.Go(func() { results[i] = ask() })
	}
	wg.Wait()
	for _, r := range results {
		withoutHotspots(r, "concurrent call")
	}
	if n := hist.calls.Load(); n != 1 {
		t.Fatalf("git log ran %d times for one HEAD, want 1", n)
	}

	hist.gate <- struct{}{}
	waitForHotspots(t, fs.srv.hotspots)
	withHotspots(ask(), "after the ranking finished")
	withHotspots(ask(), "again")
	if n := hist.calls.Load(); n != 1 {
		t.Fatalf("git log ran %d times; the cached ranking was not reused", n)
	}

	// A new commit at HEAD is a new ranking.
	setHead("0f3c1d2e4b5a69788796a5b4c3d2e1f00f1e2d3c")
	withoutHotspots(ask(), "after HEAD moved")
	if n := hist.calls.Load(); n != 2 {
		t.Fatalf("git log ran %d times after HEAD moved, want 2", n)
	}
	hist.gate <- struct{}{}
	waitForHotspots(t, fs.srv.hotspots)
	withHotspots(ask(), "after the new ranking finished")
	if n := hist.calls.Load(); n != 2 {
		t.Fatalf("git log ran %d times, want 2", n)
	}
}

// The cache keeps at most hotspotCacheSize rankings. A failed ranking, and
// one whose HEAD could not be read, serve the callers waiting on them and are
// not kept, so the next call asks again.
func TestHotspotCacheBoundsAndForgetsFailures(t *testing.T) {
	ctx := context.Background()
	c := newHotspotCache()
	runs := 0
	ok := func(context.Context) (*hotspots.Report, error) { runs++; return &hotspots.Report{}, nil }
	rank := func(key hotspotKey, compute func(context.Context) (*hotspots.Report, error)) error {
		t.Helper()
		_, ready, err := c.rank(ctx, key, 0, compute)
		if !ready && err == nil {
			t.Fatal("an unbounded wait returned before the ranking finished")
		}
		return err
	}
	for i := range hotspotCacheSize + 2 {
		if err := rank(hotspotKey{repo: "r", head: strings.Repeat("a", i+1)}, ok); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.entries) != hotspotCacheSize || len(c.order) != hotspotCacheSize {
		t.Fatalf("the cache holds %d rankings (%d ordered), cap %d", len(c.entries), len(c.order), hotspotCacheSize)
	}

	boom := errors.New("git log failed")
	failing := hotspotKey{repo: "r", head: "f"}
	if err := rank(failing, func(context.Context) (*hotspots.Report, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Fatalf("the failure was not returned: %v", err)
	}
	before := runs
	if err := rank(failing, ok); err != nil || runs != before+1 {
		t.Fatalf("a failed ranking was kept: err %v, ran %d time(s)", err, runs-before)
	}

	unknown := hotspotKey{repo: "r"}
	before = runs
	for range 2 {
		if err := rank(unknown, ok); err != nil {
			t.Fatal(err)
		}
	}
	if runs != before+2 {
		t.Fatalf("a ranking with no HEAD was cached: ran %d time(s), want 2", runs-before)
	}
}

// countingHistory is a git log that answers at once and counts its calls.
type countingHistory struct {
	commits fixedHistory
	calls   atomic.Int32
}

func (c *countingHistory) Commits(ctx context.Context, limit int) ([]hotspots.Commit, error) {
	c.calls.Add(1)
	return c.commits.Commits(ctx, limit)
}

// The hotspots tool answers from the server's ranking cache: on one index
// revision and one HEAD, the same arguments read git log once. Other
// arguments are another ranking, and answering from a kept ranking does not
// change it.
func TestHotspotsToolReusesTheRankingForOneRevision(t *testing.T) {
	t.Setenv("PATH", "")
	hist := &countingHistory{commits: fixedHistory{
		{SHA: "a", When: 1_700_000_000, Paths: []string{"svc/flow.go", "svc/store.go"}},
		{SHA: "b", When: 1_700_100_000, Paths: []string{"svc/flow.go", "svc/store.go"}},
		{SHA: "c", When: 1_700_200_000, Paths: []string{"svc/flow.go"}},
	}}
	fs := newFullServer(t, seedScope, withHistory(hist))
	root := fs.srv.deps.Config.RepoRoot
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte("a2dbf38767bd469088e94ee97a761b92deddefc8\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ask := func(args map[string]any) Response {
		t.Helper()
		res := callTool(t, fs.sess, "hotspots", args)
		if res.IsError {
			t.Fatalf("hotspots failed:\n%s", resultText(res))
		}
		return structured(t, res.StructuredContent)
	}
	first := ask(map[string]any{})
	second := ask(map[string]any{})
	if n := hist.calls.Load(); n != 1 {
		t.Fatalf("git log ran %d times for two identical questions on one revision, want 1", n)
	}
	if len(first.Items) == 0 || len(first.Items) != len(second.Items) || len(first.Notes) != len(second.Notes) {
		t.Fatalf("the second answer differs from the first: %d/%d items, %d/%d notes",
			len(first.Items), len(second.Items), len(first.Notes), len(second.Notes))
	}
	ask(map[string]any{"commits": 2})
	if n := hist.calls.Load(); n != 2 {
		t.Fatalf("git log ran %d times after a different window was asked for, want 2", n)
	}
}
