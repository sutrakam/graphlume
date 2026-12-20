package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/sharedstore"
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
	rr, closeRoots := rootRouterFor(ctx, g, opts, false)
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

// D15: a server for one project does not answer from another registered
// repository's index through root, unless --allow-any-root or
// serve.allow_any_root in user config opts in.
func TestServeRootConfinedToProject(t *testing.T) {
	isolateHome(t)
	t.Setenv(sharedstore.EnvShared, "off")
	self := sharedStoreRepo(t)
	other := sharedStoreRepo(t)
	writeFiles(t, other, map[string]string{"other.go": "package main\n\nfunc OnlyInOther() {}\n"})
	gitRun(t, other, "add", "-A")
	gitRun(t, other, "-c", "commit.gpgsign=false", "commit", "-q", "--no-verify", "-m", "other")
	for _, r := range []string{self, other} {
		if out, err := run(t, r, "init", "--index"); err != nil {
			t.Fatalf("init %s: %v\n%s", r, err, out)
		}
	}
	rootArg, _ := json.Marshal(other)
	args := json.RawMessage(`{"name":"OnlyInOther","root":` + string(rootArg) + `}`)

	ask := func(t *testing.T, allowAny bool) string {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		g := testGlobal(t, self)
		opts := agentServerOptions{}
		rr, closeRoots := rootRouterFor(ctx, g, opts, allowAny)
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
		res, err := inv.Call(ctx, "symbol", args)
		if err != nil {
			t.Fatal(err)
		}
		if rr.Pool.Len() != 0 && !rr.AllowAny {
			t.Errorf("a refused root opened a runtime")
		}
		return res.Text
	}

	got := ask(t, false)
	if strings.Contains(got, "other.go") || !strings.Contains(got, "outside the project") || !strings.Contains(got, "--allow-any-root") {
		t.Errorf("without the opt-in another repository was answered or not refused clearly:\n%s", got)
	}
	if got := ask(t, true); !strings.Contains(got, "other.go") {
		t.Errorf("with --allow-any-root another registered repository was not answered:\n%s", got)
	}
	cfgFile := filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "config.yml")
	if err := os.WriteFile(cfgFile, []byte("serve:\n  allow_any_root: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ask(t, false); !strings.Contains(got, "other.go") {
		t.Errorf("with serve.allow_any_root another registered repository was not answered:\n%s", got)
	}
	// The flag is accepted by serve.
	if out, err := run(t, self, "serve", "--allow-any-root", "--list-tools"); err != nil {
		t.Errorf("serve --allow-any-root: %v\n%s", err, out)
	}
}
