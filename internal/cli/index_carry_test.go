package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
)

// callDetail is the confidence, source and detail of the CALLS edge from the
// function caller to callee in the project's published index.
func callDetail(t *testing.T, root, caller, callee string) string {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	run, err := registry.New(db).CurrentRun(ctx)
	if err != nil || run == nil {
		t.Fatalf("no current run: %v", err)
	}
	var d string
	err = db.QueryRowContext(ctx, `
		SELECT e.confidence || '/' || e.source || ' ' || COALESCE(e.detail, '')
		  FROM edges_v e JOIN symbols s ON s.id = e.src_id JOIN symbols t ON t.id = e.dst_id
		 WHERE e.index_run_id = ? AND e.kind = 'CALLS' AND s.name = ? AND t.name = ?`,
		run.ID, caller, callee).Scan(&d)
	if err != nil {
		return ""
	}
	return d
}

// TestFullIndexKeepsTheLastGoodProofOfAPackageThatStoppedParsing: `index
// --full` over an index that was type-checked carries the compiler's proof for
// a Go package with a syntax error, lowered to high and marked, and a later
// full index of the fixed tree proves it again, exact and without the mark.
func TestFullIndexKeepsTheLastGoodProofOfAPackageThatStoppedParsing(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	files := map[string]string{
		"go.mod": "module example.com/inc\n\ngo 1.22\n",
		"p/p.go": "package p\n\nfunc F() int { return 1 }\n",
		"p/o.go": "package p\n\nfunc Other() int { return 2 }\n",
		"q/q.go": "package q\n\nimport \"example.com/inc/p\"\n\nfunc G() int { return p.F() }\n",
	}
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	step := func(args ...string) {
		t.Helper()
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	write := func(rel, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	step("init")
	step("index", "--full")
	step("resolve", "--foreground")
	const proved = "exact/compiler go/types (built in)"
	if got := callDetail(t, root, "G", "F"); got != proved {
		t.Fatalf("after resolve G>F = %q, want %q", got, proved)
	}

	write("p/o.go", "package p\n\nfunc Other() int { return 2 \n")
	step("index", "--full")
	want := "high/compiler " + registry.CarriedDetail("go/types (built in)", "p")
	if got := callDetail(t, root, "G", "F"); got != want {
		t.Fatalf("a full index over a broken package: G>F = %q, want %q", got, want)
	}
	step("resolve", "--foreground") // the real check cannot judge it either
	if got := callDetail(t, root, "G", "F"); got != want {
		t.Fatalf("after resolve of the broken tree: G>F = %q, want %q", got, want)
	}
	// Never silent: the callers table and status say it awaits re-proof.
	const reason = "compiler proof predates the edit to package p, which does not parse"
	if out, err := run(t, root, "callers", "F"); err != nil || !strings.Contains(out, reason) {
		t.Fatalf("callers F (%v) does not give the reason %q:\n%s", err, reason, out)
	}
	if out, err := run(t, root, "status"); err != nil || !strings.Contains(out, "Awaiting re-proof:") {
		t.Fatalf("status (%v) does not count the edge awaiting re-proof:\n%s", err, out)
	}

	write("p/o.go", files["p/o.go"])
	step("index", "--full")
	step("resolve", "--foreground")
	if got := callDetail(t, root, "G", "F"); got != proved || strings.Contains(got, "predates") {
		t.Fatalf("after the package parses again: G>F = %q, want %q", got, proved)
	}
}
