package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// crossFileRepo is a repository whose files call each other, so references
// exist and binding them produces edges.
func crossFileRepo(t *testing.T) string {
	t.Helper()
	root := isolate(t)
	write := func(name, body string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a/a.go", "package a\n\nfunc Alpha() int { return Beta() + Gamma() }\n")
	write("a/b.go", "package a\n\nfunc Beta() int { return Gamma() }\n")
	write("a/c.go", "package a\n\nfunc Gamma() int { return 1 }\n\nfunc Delta() int { return Alpha() }\n")
	return root
}

func refFigures(t *testing.T, dbPath string) (pending, resolved, edges int64) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: dbPath, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	q := func(sql string) int64 {
		var n int64
		if err := db.QueryRowContext(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	run := `(SELECT id FROM index_runs WHERE committed = 1 ORDER BY id DESC LIMIT 1)`
	return q(`SELECT count(*) FROM symbol_references WHERE resolution = 'pending' AND index_run_id = ` + run),
		q(`SELECT count(*) FROM symbol_references WHERE resolution = 'resolved' AND index_run_id = ` + run),
		q(`SELECT count(*) FROM edges WHERE index_run_id = ` + run)
}

func buildCrossFile(t *testing.T, userConfig string, resolve bool) (dbPath string) {
	t.Helper()
	root := crossFileRepo(t)
	if userConfig != "" {
		if err := os.WriteFile(filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "config.yml"), []byte(userConfig), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	steps := [][]string{{"init"}, {"index"}}
	if resolve {
		steps = append(steps, []string{"resolve", "--accuracy", "fast", "--no-scip"})
	}
	for _, args := range steps {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return filepath.Join(root, IndexDir, IndexFile)
}

func TestResolveBeforePublishGivesTheSameGraphAsIndexThenResolve(t *testing.T) {
	_, wantResolved, wantEdges := refFigures(t, buildCrossFile(t, "", true))
	if wantResolved == 0 || wantEdges == 0 {
		t.Fatalf("reference build bound nothing (resolved=%d edges=%d); the test cannot discriminate", wantResolved, wantEdges)
	}

	dbPath := buildCrossFile(t, "storage:\n  resolve_before_publish: true\n", false)
	pending, resolved, edges := refFigures(t, dbPath)
	if pending != 0 {
		t.Fatalf("%d references still pending in the first published revision", pending)
	}
	if resolved != wantResolved || edges != wantEdges {
		t.Fatalf("resolved=%d edges=%d, want %d %d as from index then resolve", resolved, edges, wantResolved, wantEdges)
	}
}

func TestResolveBeforePublishIsOffByDefault(t *testing.T) {
	if pending, _, _ := refFigures(t, buildCrossFile(t, "", false)); pending == 0 {
		t.Fatal("with the key unset, index bound references; it must not change for one release")
	}
}
