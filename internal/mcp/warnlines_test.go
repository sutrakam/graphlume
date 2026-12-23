package mcp

import (
	"context"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
)

// The answers below are refusals shaped as answers (guide): no tool failed,
// but there is nothing to answer from. Their first line must say so with a
// lead word, or an agent reads them as a working tool that found nothing.
// Check 8 of the pre-release audit; tests/answers covers the empty answers.

func TestUnknownRootLeadsUnknown(t *testing.T) {
	parallelTest(t)
	self := t.TempDir()
	pool := multirepo.NewPool(multirepo.RuntimePoolConfig{}, func(_ context.Context, root string) (*multirepo.Runtime, error) {
		return &multirepo.Runtime{Value: fakeRootCaller{root: root}}, nil
	})
	t.Cleanup(pool.Close)
	// With the opt-in, so the root reaches the registry check; a confined
	// server's refusal leads UNKNOWN too (TestRootRefusalLeadsUnknown).
	sess := rootTestServer(t, &RootRouter{Self: self, Registered: func() []string { return []string{self} }, Pool: pool, AllowAny: true})
	for _, tool := range []string{"callers", "references"} {
		text := resultText(callTool(t, sess, tool, map[string]any{"name": "x", "root": t.TempDir()}))
		if first := firstLine(text); !strings.HasPrefix(first, leadUnknown) || !strings.Contains(first, "not a registered repository") {
			t.Errorf("%s with an unknown root: first line = %q\n%s", tool, first, text)
		}
	}
}

func TestNoCommittedIndexLeadsUnknown(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cfg := config.Defaults()
	cfg.ProjectName = "testproj"
	srv, err := New(Deps{Registry: registry.New(db), Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	clientT, serverT := sdk.NewInMemoryTransports()
	go func() { _ = srv.Run(context.Background(), serverT) }()
	sess, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	for _, tool := range []string{"callers", "references"} {
		text := resultText(callTool(t, sess, tool, map[string]any{"name": "x"}))
		if first := firstLine(text); !strings.HasPrefix(first, leadUnknown) {
			t.Errorf("%s with no committed index: first line = %q\n%s", tool, first, text)
		}
	}
}

// An empty relationship answer whose index is part built opens INCOMPLETE and
// names why; one with rows leaves them to their own evidence.
func TestUnseenClauseLeadsOnlyAnEmptyAnswer(t *testing.T) {
	parallelTest(t)
	r := &Response{Summary: "0 caller(s) of X are recorded.", Reliability: &Reliability{Level: ReliabilityGood},
		unseenClause: "an update of the index is part way through (1 changed file(s) not applied yet)"}
	if lead := r.lead(); !strings.HasPrefix(lead, leadIncomplete+" — an update of the index is part way through") {
		t.Errorf("lead = %q", lead)
	}
	s := &Server{}
	withRow := &Response{IndexRevision: 1, Reliability: &Reliability{Level: ReliabilityGood}, Items: []Item{{Kind: "caller", Path: "a.go"}}}
	if c := s.unseenClause(context.Background(), withRow); c != "" {
		t.Errorf("an answer with rows got an unseen clause: %q", c)
	}
	unknown := &Response{IndexRevision: 1, Reliability: &Reliability{Level: ReliabilityNone},
		Provenance: &Provenance{Freshness: FreshnessBehind, BuiltAtSHA: "aaaaaaaaaa", HeadSHA: "bbbbbbbbbb"}}
	if c := s.unseenClause(context.Background(), unknown); c != "" {
		t.Errorf("an UNKNOWN answer got a second reason: %q", c)
	}
	behind := &Response{IndexRevision: 1, Reliability: &Reliability{Level: ReliabilityGood},
		Provenance: &Provenance{Freshness: FreshnessBehind, BuiltAtSHA: "aaaaaaaaaa", HeadSHA: "bbbbbbbbbb"}}
	if c := s.unseenClause(context.Background(), behind); !strings.Contains(c, "built from aaaaaaaa and HEAD is now bbbbbbbb") {
		t.Errorf("behind: clause = %q", c)
	}
}
