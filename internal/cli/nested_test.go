package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
)

// servicesRepo is a parent folder with two services, each with a Go file.
func servicesRepo(t *testing.T) (root string) {
	t.Helper()
	root = isolate(t)
	t.Setenv("HOME", t.TempDir())
	for _, svc := range []string{"svc-a", "svc-b", "ignored/svc-c"} {
		dir := filepath.Join(root, filepath.FromSlash(svc))
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("ignored/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// One repository: the services are folders of it, not projects of
	// their own.
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	return root
}

// indexOwn gives folder an index of its own.
func indexOwn(t *testing.T, folder string) {
	t.Helper()
	if out, err := run(t, folder, "init", "--index"); err != nil {
		t.Fatalf("init %s: %v\n%s", folder, err, out)
	}
	if !exists(filepath.Join(folder, IndexDir, IndexFile)) {
		t.Fatalf("%s has no index after init --index", folder)
	}
}

// A folder that holds several repositories, indexed after them: every one of
// them keeps its index, whether the folder is a repository itself or not,
// on a full rebuild and on an update, from index and from init. Indexing the
// parent with --full removed every .graphlume below it.
func TestParentIndexKeepsOtherProjectsIndexes(t *testing.T) {
	for _, tc := range []struct {
		name      string
		parentGit bool
		args      []string
	}{
		{"index --full, parent not a repository", false, []string{"index", "--full"}},
		{"index, parent not a repository", false, []string{"index"}},
		{"init --index, parent not a repository", false, []string{"init", "--index"}},
		{"index --full, parent a repository", true, []string{"index", "--full"}},
		{"index, parent a repository", true, []string{"index"}},
		{"init --index, parent a repository", true, []string{"init", "--index"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := servicesRepo(t)
			if !tc.parentGit {
				if err := os.Remove(filepath.Join(root, ".git")); err != nil {
					t.Fatal(err)
				}
			}
			// svc-a is a repository of its own, svc-b a linked one (.git is
			// a file, as in a submodule or a work tree).
			if err := os.Mkdir(filepath.Join(root, "svc-a", ".git"), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "svc-b", ".git"), []byte("gitdir: ../elsewhere\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			indexOwn(t, filepath.Join(root, "svc-a"))
			indexOwn(t, filepath.Join(root, "svc-b"))

			for _, args := range [][]string{{"init"}, tc.args, {"index"}} {
				out, err := run(t, root, args...)
				if err != nil {
					t.Fatalf("%v in the parent: %v\n%s", args, err, out)
				}
				for _, svc := range []string{"svc-a", "svc-b"} {
					if !exists(filepath.Join(root, svc, IndexDir, IndexFile)) {
						t.Fatalf("%v in the parent removed the index of %s, a project of its own:\n%s", args, svc, out)
					}
				}
				if strings.Contains(out, "Removed the index") {
					t.Fatalf("%v reported a removal:\n%s", args, out)
				}
			}
			if !exists(filepath.Join(root, IndexDir, IndexFile)) {
				t.Fatal("the parent has no index")
			}
		})
	}
}

// A parent that is not a repository leaves a plain sub-folder's index too:
// nothing says the folders below it are one project.
func TestParentOutsideGitKeepsEveryNestedIndex(t *testing.T) {
	root := servicesRepo(t)
	if err := os.Remove(filepath.Join(root, ".git")); err != nil {
		t.Fatal(err)
	}
	indexOwn(t, filepath.Join(root, "svc-a"))
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init parent: %v\n%s", err, out)
	}
	if out, err := run(t, root, "index", "--full"); err != nil {
		t.Fatalf("index --full: %v\n%s", err, out)
	}
	if !exists(filepath.Join(root, "svc-a", IndexDir, IndexFile)) {
		t.Fatal("svc-a's index was removed by a parent that is not a repository")
	}
}

func TestOwnProject(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(child, 0o750); err != nil {
		t.Fatal(err)
	}
	if ownProject(root, child) == "" {
		t.Error("a sub-folder of a folder outside git is not taken as its own project")
	}
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	if why := ownProject(root, child); why != "" {
		t.Errorf("a sub-folder of the parent's repository is its own project: %s", why)
	}
	if why := ownProject(filepath.Join(root, "a"), child); why != "" {
		t.Errorf("a parent below the repository root: %s", why)
	}
	// A repository between the parent and the folder makes it another project.
	if err := os.Mkdir(filepath.Join(root, "a", ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	if ownProject(root, child) == "" {
		t.Error("a folder inside a nested repository is not taken as another project")
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// A service indexed on its own, and then its parent: once the parent's index
// is published, the service's own index is a stale copy of part of it, so it
// is removed and the run says so. One in a folder the parent leaves out is
// not covered by the parent, and stays.
func TestParentIndexRemovesNestedIndexes(t *testing.T) {
	root := servicesRepo(t)
	for _, svc := range []string{"svc-a", "ignored/svc-c"} {
		if out, err := run(t, filepath.Join(root, filepath.FromSlash(svc)), "init", "--index"); err != nil {
			t.Fatalf("init %s: %v\n%s", svc, err, out)
		}
	}
	out, err := run(t, root, "init", "--index")
	if err != nil {
		t.Fatalf("init parent: %v\n%s", err, out)
	}
	if exists(filepath.Join(root, "svc-a", IndexDir)) {
		t.Errorf("svc-a's own index is still there:\n%s", out)
	}
	if !strings.Contains(out, "svc-a") || !strings.Contains(out, "covered by") {
		t.Errorf("the run did not say it removed svc-a's index:\n%s", out)
	}
	if !exists(filepath.Join(root, "ignored", "svc-c", IndexDir, IndexFile)) {
		t.Errorf("an index the parent does not cover was removed:\n%s", out)
	}
	if !exists(filepath.Join(root, IndexDir, IndexFile)) {
		t.Fatal("the parent's own index is gone")
	}
	// A second run has nothing to remove and says nothing about it.
	out, err = run(t, root, "index")
	if err != nil {
		t.Fatalf("index parent: %v\n%s", err, out)
	}
	if strings.Contains(out, "covered by") {
		t.Errorf("a second run reported a removal:\n%s", out)
	}
}

// --keep-nested leaves them.
func TestParentIndexKeepNested(t *testing.T) {
	root := servicesRepo(t)
	if out, err := run(t, filepath.Join(root, "svc-a"), "init", "--index"); err != nil {
		t.Fatalf("init svc-a: %v\n%s", err, out)
	}
	out, err := run(t, root, "init", "--index", "--keep-nested")
	if err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if !exists(filepath.Join(root, "svc-a", IndexDir, IndexFile)) {
		t.Errorf("--keep-nested removed svc-a's index:\n%s", out)
	}
}

// A nested index another run holds is left for the next pass.
func TestParentIndexSkipsANestedIndexInUse(t *testing.T) {
	root := servicesRepo(t)
	child := filepath.Join(root, "svc-a")
	if out, err := run(t, child, "init", "--index"); err != nil {
		t.Fatalf("init svc-a: %v\n%s", err, out)
	}
	lock, err := fs.TryLock(filepath.Join(child, IndexDir, "reindex.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Unlock() }()
	out, err := run(t, root, "init", "--index")
	if err != nil {
		t.Fatalf("init parent: %v\n%s", err, out)
	}
	if !exists(filepath.Join(child, IndexDir, IndexFile)) {
		t.Errorf("an index in use was removed:\n%s", out)
	}
	if !strings.Contains(out, "in use") {
		t.Errorf("the run did not say why it kept svc-a:\n%s", out)
	}
}

// --json reports what it removed.
func TestParentIndexJSONListsRemovedNested(t *testing.T) {
	root := servicesRepo(t)
	if out, err := run(t, filepath.Join(root, "svc-a"), "init", "--index"); err != nil {
		t.Fatalf("init svc-a: %v\n%s", err, out)
	}
	if out, err := run(t, root, "init", "--index", "--keep-nested"); err != nil {
		t.Fatalf("init parent: %v\n%s", err, out)
	}
	cmd := NewRoot()
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(os.Stderr)
	cmd.SetArgs([]string{"--project", root, "--json", "index"})
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("index --json: %v\n%s", err, buf.String())
	}
	var r struct {
		Nested []nestedOutcome `json:"nested_indexes"`
	}
	if err := json.Unmarshal(buf.Bytes(), &r); err != nil {
		t.Fatalf("%v\n%s", err, buf.String())
	}
	if len(r.Nested) != 1 || r.Nested[0].Folder != "svc-a" || !r.Nested[0].Removed {
		t.Fatalf("nested_indexes = %+v\n%s", r.Nested, buf.String())
	}
}

// runIn runs graphlume in dir with no --project, as a person typing in that
// folder does.
func runIn(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	t.Chdir(dir)
	root := NewRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(append([]string{}, args...)) // never nil: cobra reads os.Args for nil
	err := root.ExecuteContext(context.Background())
	return out.String(), err
}

// In a sub-folder the parent's index covers, init and index use that index
// instead of building a second one, and say so; a read finds it too.
func TestSubFolderUsesTheParentIndex(t *testing.T) {
	root := servicesRepo(t)
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init parent: %v\n%s", err, out)
	}
	child := filepath.Join(root, "svc-a")
	for _, args := range [][]string{{"init", "--index"}, {"index"}} {
		out, err := runIn(t, child, args...)
		if err != nil {
			t.Fatalf("%v in svc-a: %v\n%s", args, err, out)
		}
		if exists(filepath.Join(child, IndexDir)) {
			t.Fatalf("%v in svc-a built an index of its own:\n%s", args, out)
		}
		if !strings.Contains(out, "covered by the index of") {
			t.Errorf("%v in svc-a did not say it used the parent's index:\n%s", args, out)
		}
	}
	out, err := runIn(t, child, "status")
	if err != nil {
		t.Fatalf("status in svc-a: %v\n%s", err, out)
	}
}

// A sub-folder the parent leaves out is not covered, and gets its own index.
func TestIgnoredSubFolderGetsItsOwnIndex(t *testing.T) {
	root := servicesRepo(t)
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init parent: %v\n%s", err, out)
	}
	child := filepath.Join(root, "ignored", "svc-c")
	out, err := runIn(t, child, "init", "--index")
	if err != nil {
		t.Fatalf("init in svc-c: %v\n%s", err, out)
	}
	if !exists(filepath.Join(child, IndexDir, IndexFile)) {
		t.Fatalf("svc-c, which the parent does not index, got no index:\n%s", out)
	}
}

// clean in a sub-folder never reaches for the parent's index.
func TestCleanInASubFolderLeavesTheParent(t *testing.T) {
	root := servicesRepo(t)
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init parent: %v\n%s", err, out)
	}
	out, _ := runIn(t, filepath.Join(root, "svc-a"), "clean", "--yes")
	if !exists(filepath.Join(root, IndexDir, IndexFile)) {
		t.Fatalf("clean in a sub-folder removed the parent's index:\n%s", out)
	}
}
