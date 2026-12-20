package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeRootCaller answers every call with the checkout it was built for.
type fakeRootCaller struct{ root string }

func (f fakeRootCaller) Call(_ context.Context, tool string, _ json.RawMessage) (CallResult, error) {
	return CallResult{Text: "answered " + tool + " from " + f.root}, nil
}

// rootTestServer is a server over an empty committed index whose `root`
// argument is routed by rr, with a real client connected.
func rootTestServer(t *testing.T, rr *RootRouter, tune ...func(*config.Config)) *sdk.ClientSession {
	t.Helper()
	return rootTestServerWith(t, rr, func(d *Deps) {
		for _, f := range tune {
			f(&d.Config)
		}
	})
}

// rootTestServerWith is rootTestServer with the server's Deps tuned.
func rootTestServerWith(t *testing.T, rr *RootRouter, tune ...func(*Deps)) *sdk.ClientSession {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.ProjectName = "testproj"
	deps := Deps{Registry: reg, Config: cfg, RootRouter: rr}
	for _, f := range tune {
		f(&deps)
	}
	srv, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	clientT, serverT := sdk.NewInMemoryTransports()
	go func() { _ = srv.Run(context.Background(), serverT) }()
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	sess, err := client.Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess
}

// With the opt-in (AllowAny), a root that is neither a registered
// repository nor one of its linked worktrees is refused before anything is
// opened for it, including a directory whose name only starts with a
// registered one's.
func TestRootOutsideRegistryRefused(t *testing.T) {
	parallelTest(t)
	self, repo := t.TempDir(), t.TempDir()
	built := 0
	pool := multirepo.NewPool(multirepo.RuntimePoolConfig{}, func(_ context.Context, root string) (*multirepo.Runtime, error) {
		built++
		return &multirepo.Runtime{Value: fakeRootCaller{root: root}}, nil
	})
	t.Cleanup(pool.Close)
	sess := rootTestServer(t, &RootRouter{
		Self:       self,
		Registered: func() []string { return []string{self, repo} },
		Pool:       pool,
		AllowAny:   true,
	})

	sibling := repo + "x"
	if err := os.MkdirAll(sibling, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{t.TempDir(), sibling} {
		res := callTool(t, sess, "callers", map[string]any{"name": "x", "root": root})
		text := resultText(res)
		if !strings.Contains(text, "not a registered repository") {
			t.Errorf("root %s was not refused:\n%s", root, text)
		}
	}
	if built != 0 {
		t.Errorf("a refused root opened %d runtime(s)", built)
	}
	if text := resultText(callTool(t, sess, "callers", map[string]any{"name": "x"})); strings.Contains(text, "answered") {
		t.Errorf("a call without root was routed away:\n%s", text)
	}
	// The registered one is answered by its own runtime.
	res := callTool(t, sess, "callers", map[string]any{"name": "x", "root": repo})
	if text := resultText(res); !strings.Contains(text, "answered callers from "+multirepo.CanonicalPath(repo)) {
		t.Errorf("a registered root was not routed to its runtime:\n%s", text)
	}
}

// A linked worktree of a registered repository resolves to itself: the
// checkout's own index, not the repository's.
func TestRootResolvesLinkedWorktree(t *testing.T) {
	parallelTest(t)
	repo, wt := t.TempDir(), t.TempDir()
	admin := filepath.Join(repo, ".git", "worktrees", "wt")
	if err := os.MkdirAll(admin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(admin, "gitdir"), []byte(filepath.Join(wt, ".git")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+admin+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ResolveRoot([]string{repo}, filepath.Join(wt, "sub", ".."))
	if err != nil || got != multirepo.CanonicalPath(wt) {
		t.Fatalf("ResolveRoot(worktree) = %q, %v; want %s", got, err, wt)
	}
	// A checkout that only claims to be one (no back-pointer) is not.
	fake := t.TempDir()
	if err := os.WriteFile(filepath.Join(fake, ".git"), []byte("gitdir: "+admin+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveRoot([]string{repo}, fake); err == nil {
		t.Fatal("a checkout whose worktree record names another path was accepted")
	}
}

// Roots are served from the runtime pool: past its byte budget the least
// recently used one is closed, and the server's own root never takes a slot.
func TestRootPoolEvictsByBudget(t *testing.T) {
	parallelTest(t)
	self, a, b := t.TempDir(), t.TempDir(), t.TempDir()
	var mu sync.Mutex
	closed := map[string]int{}
	pool := multirepo.NewPool(multirepo.RuntimePoolConfig{MaxBytes: 100}, func(_ context.Context, root string) (*multirepo.Runtime, error) {
		return &multirepo.Runtime{
			Value: fakeRootCaller{root: root},
			Bytes: 60,
			Close: func() { mu.Lock(); closed[root]++; mu.Unlock() },
		}, nil
	})
	t.Cleanup(pool.Close)
	sess := rootTestServer(t, &RootRouter{
		Self:       self,
		Registered: func() []string { return []string{self, a, b} },
		Pool:       pool,
		AllowAny:   true,
	})

	if text := resultText(callTool(t, sess, "callers", map[string]any{"name": "x", "root": self})); strings.Contains(text, "answered") {
		t.Fatalf("the server's own root was routed away:\n%s", text)
	}
	if pool.Len() != 0 {
		t.Fatalf("the server's own root took a pool entry: %d", pool.Len())
	}
	for _, root := range []string{a, b} {
		if text := resultText(callTool(t, sess, "callers", map[string]any{"name": "x", "root": root})); !strings.Contains(text, "from "+multirepo.CanonicalPath(root)) {
			t.Fatalf("root %s not answered by its runtime:\n%s", root, text)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if pool.Len() != 1 || pool.Bytes() != 60 {
		t.Errorf("pool holds %d runtime(s), %d bytes; want 1 and 60", pool.Len(), pool.Bytes())
	}
	if closed[multirepo.CanonicalPath(a)] != 1 || closed[multirepo.CanonicalPath(b)] != 0 {
		t.Errorf("eviction closed %v; want only %s", closed, a)
	}
}

// On a profile that advertises an output schema, the unknown-root answer is
// not an error, so it carries structuredContent that the schema accepts
// (E2E D3): a client that validates results otherwise rejects it.
func TestUnknownRootAnswerCarriesStructuredContent(t *testing.T) {
	parallelTest(t)
	self := t.TempDir()
	pool := multirepo.NewPool(multirepo.RuntimePoolConfig{}, func(_ context.Context, root string) (*multirepo.Runtime, error) {
		return &multirepo.Runtime{Value: fakeRootCaller{root: root}}, nil
	})
	t.Cleanup(pool.Close)
	sess := rootTestServer(t, &RootRouter{Self: self, Registered: func() []string { return []string{self} }, Pool: pool},
		func(c *config.Config) { c.MCPProfile = config.MCPFull })
	for _, tool := range []string{"symbol", "callers", "search"} {
		res := callTool(t, sess, tool, map[string]any{"name": "x", "query": "x", "root": "/nonexistent/root"})
		if res.IsError {
			t.Fatalf("%s: unknown root is guidance, not an error:\n%s", tool, resultText(res))
		}
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil || res.StructuredContent == nil {
			t.Fatalf("%s: no structuredContent:\n%s", tool, resultText(res))
		}
		var body struct {
			Summary *string `json:"summary"`
		}
		if err := json.Unmarshal(raw, &body); err != nil || body.Summary == nil || !strings.HasPrefix(*body.Summary, "UNKNOWN") {
			t.Errorf("%s: structuredContent lacks the summary the schema requires: %s", tool, raw)
		}
	}
}
