package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/store"
)

// setIndexed runs SQL on a project's index, for states a test cannot reach by
// indexing small files.
func setIndexed(t *testing.T, root string, stmts ...string) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, q := range stmts {
		if _, err := db.ExecWrite(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func lineOf(out, label string) string {
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), label) {
			return l
		}
	}
	return ""
}

// TestStatusDoesNotCallADegradedIndexReady: status printed "Index: DEGRADED" and
// "Health: ready", and blamed the SQL files for a YAML file's parse (audit F5).
func TestStatusDoesNotCallADegradedIndexReady(t *testing.T) {
	parallelTest(t)
	root := indexedFiles(t, map[string]string{
		"main.go":           "package main\n\nfunc main() {}\n",
		"db/schema.sql":     "CREATE TABLE users (id INT);\n",
		"db/store.go":       "package db\n\nfunc Open() {}\n",
		"deploy/values.yml": "a: 1\n",
	})
	setIndexed(t, root,
		`UPDATE files SET parse_status='partial', parse_error='budget_exceeded: stopped' WHERE path='deploy/values.yml'`,
		`UPDATE index_runs SET status='degraded', parse_failures=1`)
	out, err := run(t, root, "status")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, out)
	}
	if h := lineOf(out, "Health:"); strings.Contains(h, "ready") || !strings.Contains(h, "degraded") || !strings.Contains(h, "1 file") {
		t.Errorf("a degraded index is reported as %q:\n%s", h, out)
	}
	js, err := run(t, root, "--json", "status")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(js, "reached parse ceiling") || !strings.Contains(js, "every file parsed") {
		t.Errorf("the SQL files are blamed for another file's parse:\n%s", js)
	}

	// The SQL file itself.
	setIndexed(t, root,
		`UPDATE files SET parse_status='ok', parse_error='' WHERE path='deploy/values.yml'`,
		`UPDATE files SET parse_status='skipped', parse_error='text_only' WHERE path='db/schema.sql'`)
	if js, _ = run(t, root, "--json", "status"); strings.Contains(js, "every file parsed") || !strings.Contains(js, "1 of 1 not fully parsed") {
		t.Errorf("a SQL file that was not parsed is counted as parsed:\n%s", js)
	}

	// Source under a folder named db is source.
	setIndexed(t, root, `UPDATE files SET parse_status='failed', parse_error='x' WHERE path='db/store.go'`)
	if out, _ = run(t, root, "status"); strings.Contains(out, "codebase is intact") {
		t.Errorf("a Go file that failed to parse leaves the codebase intact:\n%s", out)
	}
	if out, _ = run(t, root, "doctor"); strings.Contains(out, "codebase is intact") {
		t.Errorf("doctor: a Go file that failed to parse leaves the codebase intact:\n%s", out)
	}
}

// TestBlindspotsDoNotClaimCompleteness: "Graph and configurations are complete"
// was printed over files only scanned line by line (audit F6).
func TestBlindspotsDoNotClaimCompleteness(t *testing.T) {
	parallelTest(t)
	root := indexedFiles(t, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	out, err := run(t, root, "blindspots")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "are complete") || !strings.Contains(out, "not proof") {
		t.Errorf("finding nothing is reported as completeness:\n%s", out)
	}
	setIndexed(t, root, `UPDATE files SET parse_status='skipped', parse_error='oversized: 5 MB' WHERE path='main.go'`)
	if out, _ = run(t, root, "blindspots"); !strings.Contains(out, "unparsed_file: 1") || !strings.Contains(out, "line scan") {
		t.Errorf("a file that was only line-scanned is not a blind spot:\n%s", out)
	}
}

// TestStatusNamesSkippedSubmodules: a submodule's code was left out in silence
// (audit F7).
func TestStatusNamesSkippedSubmodules(t *testing.T) {
	parallelTest(t)
	files := map[string]string{
		"main.go": "package main\n\nfunc main() {}\n",
		".gitmodules": "[submodule \"lib\"]\n\tpath = vendored/lib\n\turl = ../lib\n" +
			"[submodule \"gone\"]\n\tpath = not/here\n[submodule \"out\"]\n\tpath = ../outside\n",
		"vendored/lib/.git": "gitdir: ../../.git/modules/lib\n",
		"vendored/lib/a.go": "package lib\n\nfunc A() {}\n",
	}
	root := indexedFiles(t, files)
	for _, cmd := range []string{"status", "index"} {
		out, err := run(t, root, cmd)
		if err != nil {
			t.Fatalf("%s: %v\n%s", cmd, err, out)
		}
		l := lineOf(out, "Submodules:")
		if !strings.Contains(l, "1 not indexed") || !strings.Contains(l, "vendored/lib") || !strings.Contains(l, "index.submodules") {
			t.Errorf("%s does not name the skipped submodule: %q\n%s", cmd, l, out)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".graphlume.yml"), []byte("index:\n  submodules: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, _ := run(t, root, "status"); lineOf(out, "Submodules:") != "" {
		t.Errorf("a submodule that is walked is said to be skipped:\n%s", out)
	}
}

// TestASharedNameKeepsTheWarning: with two types of one name the command
// answered for one of them and dropped the tool's INCOMPLETE line, so a bare
// "none declared" was all it said (audit A14).
func TestASharedNameKeepsTheWarning(t *testing.T) {
	parallelTest(t)
	root := indexedFiles(t, map[string]string{
		"a/Base.java": "package a;\npublic interface Base {\n  void run();\n}\n",
		"b/Base.java": "package b;\npublic interface Base {\n  void stop();\n}\n",
		"a/Mid.java":  "package a;\npublic class Mid implements Base {\n  public void run() {}\n}\n",
		"a/Use.java":  "package a;\npublic class Use {\n  void go(Base b) { b.run(); }\n}\n",
	})
	for _, cmd := range []string{"implementations", "references"} {
		out, err := run(t, root, cmd, "Base")
		if err != nil {
			t.Fatalf("%s: %v\n%s", cmd, err, out)
		}
		tool := map[string]string{"implementations": "implementations", "references": "references"}[cmd]
		want, err := run(t, root, "--json", "tool", "call", tool, "name=Base", "path=a/Base.java", "line=2", "limit=100")
		if err != nil {
			t.Fatalf("tool: %v\n%s", err, want)
		}
		if !strings.Contains(out, "of Base (a/Base.java:2)") && !strings.Contains(out, "Base (a/Base.java:2)") {
			t.Errorf("%s drops the tool's line for the definition it answers for:\n%s\ntool:\n%s", cmd, out, want)
		}
	}
	out, err := run(t, root, "implementations", "Base", "--path", "b/Base.java", "--line", "2")
	if err != nil || !strings.Contains(out, "at b/Base.java:2") {
		t.Errorf("--path and --line do not choose the definition: %v\n%s", err, out)
	}
	if out, err := run(t, root, "implementations", "Base", "--line", "99"); err == nil {
		t.Errorf("a --line with no definition is answered for another one:\n%s", out)
	}
}
