package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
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
