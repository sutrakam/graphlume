package context

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// gateRegistry holds every catalogue lookup until release is closed, and
// counts how many lookups were started.
type gateRegistry struct {
	Registry
	calls   *atomic.Int32
	entered chan struct{}
	once    *sync.Once
	release chan struct{}
}

func (g gateRegistry) CatalogueFingerprint(ctx context.Context, runID int64) (registry.Fingerprint, error) {
	g.calls.Add(1)
	g.once.Do(func() { close(g.entered) })
	select {
	case <-g.release:
		return g.Registry.CatalogueFingerprint(ctx, runID)
	case <-ctx.Done():
		return registry.Fingerprint{}, ctx.Err()
	}
}

// The caller that started a shared lookup cancelling it must not fail the
// callers waiting on the same lookup: the work runs on its own context.
func TestPromptFlightCancelledLeaderDoesNotFailFollowers(t *testing.T) {
	reg, g, runID := paymentFixture(t)
	gate := gateRegistry{Registry: reg, calls: &atomic.Int32{}, entered: make(chan struct{}),
		once: &sync.Once{}, release: make(chan struct{})}
	opts := PromptOptions{
		RawPrompt: "fix the payment callback handler in the cancelled-leader test",
		Enabled:   true,
		Mode:      PromptModeAlways,
		Timeout:   5 * time.Second,
	}

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leader := make(chan PromptSpec, 1)
	go func() {
		spec, err := GroundPrompt(leaderCtx, NewAssembler(), gate, g, runID, opts)
		if err != nil {
			t.Errorf("leader: %v", err)
		}
		leader <- spec
	}()
	<-gate.entered

	follower := make(chan PromptSpec, 1)
	go func() {
		spec, err := GroundPrompt(context.Background(), NewAssembler(), gate, g, runID, opts)
		if err != nil {
			t.Errorf("follower: %v", err)
		}
		follower <- spec
	}()
	time.Sleep(50 * time.Millisecond) // let the follower join the flight
	cancelLeader()

	ls := <-leader
	if ls.Grounded || ls.Reason != "timeout_fallback" {
		t.Fatalf("the cancelled leader should fall back on its own, got %+v", ls)
	}
	close(gate.release)
	fs := <-follower
	if !fs.Grounded {
		t.Fatalf("the follower failed with the leader: %+v", fs)
	}
	if n := gate.calls.Load(); n != 1 {
		t.Fatalf("%d lookups ran; the two callers should have shared one", n)
	}
}

// changedFiles is a working tree whose changed files are files, read at
// once.
func changedFiles(files ...string) func(context.Context) ([]string, string) {
	return func(context.Context) ([]string, string) { return files, "" }
}

// Two lookups that differ in anything the lookup reads must not be shared;
// the same lookup asked twice must.
func TestPromptFlightKeySeparatesQuestions(t *testing.T) {
	base := PromptOptions{RawPrompt: "fix the callback", Mode: PromptModeAuto, MaxTokens: 1200,
		Timeout: 200 * time.Millisecond, RepoRoot: "/repo", ScopeDir: "svc"}
	k := promptFlightKey(1, base)
	if k != promptFlightKey(1, base) {
		t.Fatal("the same question produced two keys")
	}
	same := base
	same.RawPrompt = "  fix the callback \n"
	if promptFlightKey(1, same) != k {
		t.Fatal("surrounding whitespace changed the key")
	}
	variants := map[string]func(o *PromptOptions) int64{
		"run id":     func(o *PromptOptions) int64 { return 2 },
		"prompt":     func(o *PromptOptions) int64 { o.RawPrompt = "fix the handler"; return 1 },
		"repo root":  func(o *PromptOptions) int64 { o.RepoRoot = "/elsewhere"; return 1 },
		"scope":      func(o *PromptOptions) int64 { o.ScopeDir = "web"; return 1 },
		"budget":     func(o *PromptOptions) int64 { o.MaxTokens = 400; return 1 },
		"timeout":    func(o *PromptOptions) int64 { o.Timeout = time.Second; return 1 },
		"fast path":  func(o *PromptOptions) int64 { o.FastColdStart = true; return 1 },
		"field join": func(o *PromptOptions) int64 { o.RepoRoot, o.ScopeDir = "/repos", "vc"; return 1 },
	}
	for name, mutate := range variants {
		o := base
		run := mutate(&o)
		if promptFlightKey(run, o) == k {
			t.Errorf("a different %s shared the key", name)
		}
	}
}

// What comes from the caller's working tree is added after the shared
// lookup, so two callers on different trees share one lookup and each
// answer carries its own HEAD and changed files.
func TestPromptFlightSharesTheLookupAcrossWorkingTrees(t *testing.T) {
	reg, g, runID := paymentFixture(t)
	gate := gateRegistry{Registry: reg, calls: &atomic.Int32{}, entered: make(chan struct{}),
		once: &sync.Once{}, release: make(chan struct{})}
	base := PromptOptions{
		RawPrompt:   "fix the payment callback handler in the shared-lookup test",
		Enabled:     true,
		Mode:        PromptModeAlways,
		Timeout:     5 * time.Second,
		IncludeDiff: true,
		BuiltAtSHA:  "1111111111111111111111111111111111111111",
	}
	first, second := base, base
	first.HeadSHA, first.Changes = base.BuiltAtSHA, changedFiles("billing/a.go")
	second.HeadSHA, second.Changes = "2222222222222222222222222222222222222222", changedFiles("billing/b.go")

	answers := make(chan PromptSpec, 2)
	ask := func(o PromptOptions) {
		spec, err := GroundPrompt(context.Background(), NewAssembler(), gate, g, runID, o)
		if err != nil {
			t.Errorf("GroundPrompt: %v", err)
		}
		answers <- spec
	}
	go ask(first)
	<-gate.entered
	go ask(second)
	time.Sleep(50 * time.Millisecond) // let the second caller join the flight
	close(gate.release)
	got := map[string]PromptSpec{}
	for range 2 {
		s := <-answers
		if !s.Grounded || len(s.DiffFiles) != 1 {
			t.Fatalf("want a grounded answer with its own changed file, got %+v", s)
		}
		got[s.DiffFiles[0]] = s
	}
	if n := gate.calls.Load(); n != 1 {
		t.Fatalf("%d lookups ran; callers on two working trees should have shared one", n)
	}
	a, b := got["billing/a.go"], got["billing/b.go"]
	if a.IndexStale || !b.IndexStale {
		t.Fatalf("each answer must judge staleness by its own HEAD: a stale=%v, b stale=%v", a.IndexStale, b.IndexStale)
	}
	if strings.Contains(a.GroundedPrompt, "billing/b.go") || !strings.Contains(b.GroundedPrompt, "uncommitted: billing/b.go") {
		t.Fatalf("changed files crossed between callers:\n%s\n---\n%s", a.GroundedPrompt, b.GroundedPrompt)
	}
}
