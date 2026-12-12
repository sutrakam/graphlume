package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/suspect"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func driftCount(m map[string][]string) int {
	n := 0
	for _, v := range m {
		n += len(v)
	}
	return n
}

func TestDriftReportsMissingAndStale(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"main.go": "package main\n\nfunc a() { b() }\nfunc b() {}\nfunc c() {}\n",
	})
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	rep, err := auditDrift(t.Context(), root, filepath.Join(root, IndexDir, IndexFile))
	if err != nil {
		t.Fatal(err)
	}
	if driftCount(rep.Missing)+driftCount(rep.Stale) != 0 || rep.Compared == 0 {
		t.Fatalf("fresh index drifted: %+v", rep)
	}

	// Edit the tree without re-indexing: a->b goes away (stale in the live
	// index), c->b appears (missing from it).
	writeFiles(t, root, map[string]string{
		"main.go": "package main\n\nfunc a() {}\nfunc b() {}\nfunc c() { b() }\n",
	})
	rep, err = auditDrift(t.Context(), root, filepath.Join(root, IndexDir, IndexFile))
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Missing["CALLS"]) != 1 || len(rep.Stale["CALLS"]) != 1 {
		t.Fatalf("want one missing and one stale calls edge, got %+v", rep)
	}
}

func TestDriftUsesWorkingTreeSnapshot(t *testing.T) {
	parallelTest(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := isolate(t)
	writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc a() {}\nfunc b() {}\n"})
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x"}} {
		c := exec.Command("git", args...)
		c.Dir = root
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	// An uncommitted edit, indexed: the clean rebuild must see it too.
	writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc a() { b() }\nfunc b() {}\n"})
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	rep, err := auditDrift(t.Context(), root, filepath.Join(root, IndexDir, IndexFile))
	if err != nil {
		t.Fatal(err)
	}
	if driftCount(rep.Missing)+driftCount(rep.Stale) != 0 {
		t.Fatalf("drift against HEAD instead of the working tree: %+v", rep)
	}
	if rep.Compared == 0 {
		t.Fatalf("clean build compared no edges: %+v", rep)
	}
	// The call a -> b exists only in the uncommitted edit; a snapshot of HEAD
	// would not produce it.
	if !hasCallsEdge(rep.edges, "a", "b") {
		t.Fatalf("clean build lacks the uncommitted CALLS edge a -> b: %v", rep.edges)
	}
}

// hasCallsEdge reports whether edges holds a CALLS edge from the function
// named src to the function named dst, whatever their file and package
// prefix (ends read "path::qualified" with ":" or "." before the name).
func hasCallsEdge(edges map[string]string, src, dst string) bool {
	named := func(end, name string) bool {
		return strings.HasSuffix(end, ":"+name) || strings.HasSuffix(end, "."+name)
	}
	for k, kind := range edges {
		if kind != "CALLS" {
			continue
		}
		ends := strings.SplitN(k[len(kind)+1:], " -> ", 2)
		if len(ends) == 2 && named(ends[0], src) && named(ends[1], dst) {
			return true
		}
	}
	return false
}

func TestDriftSnapshotCopiesOnlyIndexedFiles(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"main.go":             "package main\n\nfunc main() {}\n",
		".gitignore":          "ignored.go\n",
		"ignored.go":          "package main\n\nfunc ignored() {}\n",
		"vendor/dep/dep.go":   "package dep\n\nfunc Dep() {}\n",
		config.RepoConfigName: "{}\n",
	})
	if err := os.WriteFile(filepath.Join(root, "blob.go"), []byte("package main\x00\x01\x02\xff\xfe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "main.go"), filepath.Join(root, "link.go")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	dst := t.TempDir()
	if err := snapshotTree(t.Context(), root, dst); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"main.go", config.RepoConfigName} {
		if _, err := os.Lstat(filepath.Join(dst, rel)); err != nil {
			t.Errorf("%s not copied: %v", rel, err)
		}
	}
	for _, rel := range []string{"ignored.go", "vendor/dep/dep.go", "blob.go", "link.go"} {
		if _, err := os.Lstat(filepath.Join(dst, filepath.FromSlash(rel))); !os.IsNotExist(err) {
			t.Errorf("%s copied into the snapshot (err=%v)", rel, err)
		}
	}
}

func TestDoctorSuspectEdgesReportsAndIsQuiet(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc a() { b() }\nfunc b() {}\n"})
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	out, err := run(t, root, "doctor", "--suspect-edges")
	if err != nil {
		t.Fatalf("doctor --suspect-edges: %v\n%s", err, out)
	}
	if !strings.Contains(out, "No suspect edges") {
		t.Fatalf("single-language repo should have none: %s", out)
	}
}

// TestDriftCleanBuildIsNonInteractive: at a terminal the clean build must not
// start the guided indexer setup (it would read the user's keystrokes while
// its prompts go nowhere) nor hand compiler indexers to a background process
// in a directory that is deleted on return.
func TestDriftCleanBuildIsNonInteractive(t *testing.T) {
	root := isolate(t)
	writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc a() { b() }\nfunc b() {}\n"})
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	prevTTY, prevCI, prevRunner := setupInteractive, inCIOrContainer, newSetupRunner
	t.Cleanup(func() { setupInteractive, inCIOrContainer, newSetupRunner = prevTTY, prevCI, prevRunner })
	setupInteractive = func() bool { return true }
	inCIOrContainer = func() bool { return false }
	t.Setenv("GRAPHLUME_ENRICH", "background")
	guided := false
	// Init's plain hints use the same runner; only a call from the guided
	// setup counts.
	newSetupRunner = func() setupRunner {
		if strings.Contains(string(debug.Stack()), "runGuidedSetup") {
			guided = true
		}
		return prevRunner()
	}
	rep, err := auditDrift(t.Context(), root, filepath.Join(root, IndexDir, IndexFile))
	if err != nil {
		t.Fatal(err)
	}
	if guided {
		t.Fatal("the clean build started the guided indexer setup at a terminal")
	}
	if rep.drifted() {
		t.Fatalf("fresh index drifted: %+v", rep)
	}
}

// TestDriftIgnoresCompilerOnlyEdges: the clean build runs no external
// compiler indexer, so an edge only one proved is not reported as stale.
func TestDriftIgnoresCompilerOnlyEdges(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc a() {}\nfunc b() {}\n"})
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	dbPath := filepath.Join(root, IndexDir, IndexFile)
	db, err := store.Open(t.Context(), store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `
INSERT INTO edges_v (index_run_id, src_id, dst_id, kind, confidence, source)
SELECT r.id, s.id, d.id, 'CALLS', 'exact', 'compiler'
FROM index_runs r, symbols s, symbols d
WHERE r.committed = 1 AND s.index_run_id = r.id AND d.index_run_id = r.id AND s.name = 'a' AND d.name = 'b'`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	rep, err := auditDrift(t.Context(), root, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if rep.drifted() {
		t.Fatalf("a compiler-only edge was reported as drift: %+v", rep)
	}
}

func TestSuspectReportSaysWhenCut(t *testing.T) {
	var in []suspect.Edge
	for i := 0; i < 3; i++ {
		in = append(in, suspect.Edge{Kind: "CALLS", Confidence: "low", Src: "a.go::A", Dst: "b.py::B",
			SrcFile: "a.go", DstFile: "b.py", SrcLang: "go", DstLang: "python", Line: i + 1})
	}
	rep, err := rankSuspects(t.Context(), in, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Suspects) != 2 || rep.Total != 3 || !rep.Truncated {
		t.Fatalf("want 2 of 3, truncated: %+v", rep)
	}
	var buf strings.Builder
	writeSuspectReport(&buf, rep)
	if !strings.HasPrefix(buf.String(), "INCOMPLETE: the top 2 of 3 ") {
		t.Fatalf("text report hides the cut: %s", buf.String())
	}
}
