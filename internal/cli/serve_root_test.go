package cli

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/sharedstore"
)

// A server of the main checkout answers for a linked worktree of it when a
// call names the worktree as root: a function added only in the worktree is
// found with root and not without.
func TestServeAnswersForLinkedWorktree(t *testing.T) {
	home := isolateHome(t)
	t.Setenv(sharedstore.EnvShared, "off")
	root := sharedStoreRepo(t)
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	wt := filepath.Join(t.TempDir(), "wt")
	gitRun(t, root, "worktree", "add", "-q", "-b", "feature", wt)
	writeFiles(t, wt, map[string]string{"extra.go": "package main\n\nfunc OnlyInWorktree() { helper() }\n"})
	if out, err := run(t, wt, "init", "--index"); err != nil {
		t.Fatalf("init in the worktree: %v\n%s", err, out)
	}
	// Reached as a linked worktree of the registered repository, not as a
	// registered repository of its own.
	if err := multirepo.UnregisterProject(context.Background(), home, wt); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g := testGlobal(t, root)
	opts := agentServerOptions{}
	rr, closeRoots := rootRouterFor(ctx, g, opts)
	defer closeRoots()
	opts.RootRouter = rr
	srv, stop, err := openAgentServer(ctx, g, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	inv, err := srv.NewInvoker(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inv.Close() }()

	ask := func(args string) string {
		t.Helper()
		res, err := inv.Call(ctx, "symbol", json.RawMessage(args))
		if err != nil {
			t.Fatal(err)
		}
		return res.Text
	}
	rootArg, _ := json.Marshal(wt)
	if got := ask(`{"name":"OnlyInWorktree","root":` + string(rootArg) + `}`); !strings.Contains(got, "extra.go") {
		t.Errorf("with root set to the worktree, its function is not found:\n%s", got)
	}
	if got := ask(`{"name":"OnlyInWorktree"}`); strings.Contains(got, "extra.go") {
		t.Errorf("without root, the worktree's function was found in the main checkout:\n%s", got)
	}
	if rr.Pool.Len() != 1 {
		t.Errorf("the worktree's runtime is not pooled: %d", rr.Pool.Len())
	}
}
