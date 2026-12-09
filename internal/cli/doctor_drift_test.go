package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func driftCount(m map[string][]string) int {
	n := 0
	for _, v := range m {
		n += len(v)
	}
	return n
}

func TestDriftReportsMissingAndStale(t *testing.T) {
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
	if _, err := os.Stat(filepath.Join(root, "main.go")); err != nil {
		t.Fatal(err)
	}
}
