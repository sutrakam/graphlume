package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// indexedProject returns a project root with one Go file, initialised, indexed.
func indexedProject(t *testing.T) string {
	t.Helper()
	root := isolate(t)
	src := "package main\n\nfunc a() { b() }\n\nfunc b() {}\n"
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return root
}

// TestResolveReportsARefusedSCIPIndex: an index.scip in the repository is
// named in the output whatever it holds, and is not read. A silent skip could
// not be told from "no SCIP index present".
func TestResolveReportsARefusedSCIPIndex(t *testing.T) {
	parallelTest(t)
	root := indexedProject(t)
	if err := os.WriteFile(filepath.Join(root, "index.scip"), []byte("not a scip index"), 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, root, "resolve")
	if err != nil {
		t.Fatalf("an index.scip in the repository must not fail resolve: %v\n%s", err, out)
	}
	if !strings.Contains(out, "NOT imported: unverified") || !strings.Contains(out, "index.scip") {
		t.Errorf("output does not report the refused index:\n%s", out)
	}

	jsonOut, err := run(t, root, "--json", "resolve")
	if err != nil {
		t.Fatalf("resolve --json: %v\n%s", err, jsonOut)
	}
	if !strings.Contains(jsonOut, `"scip"`) || !strings.Contains(jsonOut, `"reason": "unverified"`) {
		t.Errorf("JSON output has no scip reason field:\n%s", jsonOut)
	}
}

func TestResolveNoSCIPSkipsAutoImport(t *testing.T) {
	parallelTest(t)
	root := indexedProject(t)
	if err := os.WriteFile(filepath.Join(root, "index.scip"), []byte("not a scip index"), 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, root, "resolve", "--no-scip")
	if err != nil {
		t.Fatalf("resolve --no-scip: %v\n%s", err, out)
	}
	if strings.Contains(out, "SCIP:") {
		t.Errorf("--no-scip still looked for an index:\n%s", out)
	}
}

func TestResolveWithoutSCIPIndexSaysNothing(t *testing.T) {
	parallelTest(t)
	root := indexedProject(t)
	out, err := run(t, root, "resolve")
	if err != nil {
		t.Fatalf("resolve: %v\n%s", err, out)
	}
	if strings.Contains(out, "SCIP:") {
		t.Errorf("no index.scip present, yet output mentions SCIP:\n%s", out)
	}
}
