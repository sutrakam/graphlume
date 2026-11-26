package context

import (
	"context"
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

// Two questions that differ in anything that changes the answer must not
// share a lookup; the same question asked twice must.
func TestPromptFlightKeySeparatesQuestions(t *testing.T) {
	base := PromptOptions{RawPrompt: "fix the callback", Mode: PromptModeAuto, MaxTokens: 1200,
		Timeout: 200 * time.Millisecond, BuiltAtSHA: "aaa", HeadSHA: "bbb"}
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
		"built sha":  func(o *PromptOptions) int64 { o.BuiltAtSHA = "ccc"; return 1 },
		"guardrails": func(o *PromptOptions) int64 { o.PolicyGuardrails = []string{"no db in handlers"}; return 1 },
		"diff files": func(o *PromptOptions) int64 { o.DiffFiles = []string{"a.go"}; return 1 },
		"repo root":  func(o *PromptOptions) int64 { o.RepoRoot = "/elsewhere"; return 1 },
		"fast path":  func(o *PromptOptions) int64 { o.FastColdStart = true; return 1 },
		"field join": func(o *PromptOptions) int64 { o.BuiltAtSHA, o.HeadSHA = "aaab", "bb"; return 1 },
	}
	for name, mutate := range variants {
		o := base
		run := mutate(&o)
		if promptFlightKey(run, o) == k {
			t.Errorf("a different %s shared the key", name)
		}
	}
}
