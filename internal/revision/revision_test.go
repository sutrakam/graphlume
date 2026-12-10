package revision

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// repoWithTwoCommits makes a repository whose first commit holds old.go and
// whose second removes it, and returns the root and both commit ids.
func repoWithTwoCommits(t *testing.T) (root, first, second string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	root = t.TempDir()
	git(t, root, "init", "-q")
	if err := os.WriteFile(filepath.Join(root, "old.go"), []byte("package p\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", ".")
	git(t, root, "commit", "-q", "-m", "one")
	first = git(t, root, "rev-parse", "HEAD")
	git(t, root, "rm", "-q", "old.go")
	if err := os.WriteFile(filepath.Join(root, "new.go"), []byte("package p\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, root, "add", ".")
	git(t, root, "commit", "-q", "-m", "two")
	second = git(t, root, "rev-parse", "HEAD")
	return root, first, second
}

// writeIndex writes a committed index holding one row per file, with the
// given parse status, at path.
func writeIndex(t *testing.T, path string, files map[string]string) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for p, status := range files {
		perr := ""
		if status == model.ParseStatusFailed {
			perr = "unspecified: the parser gave up"
		}
		if _, err := w.AddFile(ctx, &model.File{Path: p, Language: "go", ContentHash: "h", SizeBytes: 10, ParseStatus: status, ParseError: perr}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
}

// noSnapshot is a finder for a store that holds nothing.
func noSnapshot(string, string) (string, error) { return "", ErrNotKept }

// TestAtRevisionAnswersOldCallers: a revision the store does not keep is
// checked out into a temporary tree at that commit, the builder indexes that
// tree (and sees the files of that commit, not of HEAD), and the index is
// labelled with the commit.
func TestAtRevisionAnswersOldCallers(t *testing.T) {
	root, first, _ := repoWithTwoCommits(t)
	var sawOld, sawNew bool
	build := func(_ context.Context, tree string) (string, error) {
		_, errOld := os.Stat(filepath.Join(tree, "old.go"))
		_, errNew := os.Stat(filepath.Join(tree, "new.go"))
		sawOld, sawNew = errOld == nil, errNew == nil
		p := filepath.Join(tree, ".graphlume", "index.db")
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return "", err
		}
		writeIndex(t, p, map[string]string{"old.go": model.ParseStatusOK})
		return p, nil
	}
	ix, err := Open(context.Background(), root, "HEAD~1", Options{Find: noSnapshot, Build: build, TempDir: t.TempDir()})
	if err != nil {
		t.Fatalf("open at HEAD~1: %v", err)
	}
	defer func() { _ = ix.Close() }()
	if !sawOld || sawNew {
		t.Fatalf("the builder saw old.go=%v new.go=%v; want the tree of the first commit", sawOld, sawNew)
	}
	if ix.Commit != first || ix.Source != SourceTemporary {
		t.Fatalf("got commit %s source %s, want %s %s", ix.Commit, ix.Source, first, SourceTemporary)
	}
	if !strings.Contains(ix.Label(), first[:12]) {
		t.Errorf("label %q does not name the commit", ix.Label())
	}
	if _, err := os.Stat(ix.Path); err != nil {
		t.Fatalf("the index is not where Path says: %v", err)
	}

	// A kept snapshot is used as it is: no tree, no build.
	kept := filepath.Join(t.TempDir(), "index.db")
	writeIndex(t, kept, map[string]string{"old.go": model.ParseStatusOK})
	find := func(_, c string) (string, error) {
		if c == first {
			return kept, nil
		}
		return "", ErrNotKept
	}
	built := false
	ix2, err := Open(context.Background(), root, first[:9], Options{Find: find, Build: func(context.Context, string) (string, error) {
		built = true
		return "", errors.New("not wanted")
	}})
	if err != nil {
		t.Fatalf("open the kept snapshot: %v", err)
	}
	defer func() { _ = ix2.Close() }()
	if built || ix2.Path != kept || ix2.Source != SourceSnapshot {
		t.Fatalf("built=%v path=%s source=%s; want the kept snapshot", built, ix2.Path, ix2.Source)
	}

	// A revision git cannot name, and one that looks like an option, fail.
	for _, bad := range []string{"no-such-branch", "--output=/tmp/x", ""} {
		if _, err := Open(context.Background(), root, bad, Options{Find: noSnapshot, Build: build}); err == nil {
			t.Errorf("Open(%q) succeeded", bad)
		}
	}
}

// TestAtRevisionParseFailuresReported: the files the index of that revision
// could not parse are counted and named in its notes, so an answer there is
// not taken as complete.
func TestAtRevisionParseFailuresReported(t *testing.T) {
	root, _, _ := repoWithTwoCommits(t)
	build := func(_ context.Context, tree string) (string, error) {
		p := filepath.Join(tree, "built.db")
		writeIndex(t, p, map[string]string{"old.go": model.ParseStatusOK, "broken.go": model.ParseStatusFailed})
		return p, nil
	}
	ix, err := Open(context.Background(), root, "HEAD~1", Options{Find: noSnapshot, Build: build, TempDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ix.Close() }()
	if got := ix.Parse.Abandoned(); got != 1 {
		t.Fatalf("abandoned files %d, want 1", got)
	}
	notes := strings.Join(ix.Notes(), "\n")
	if !strings.Contains(notes, "broken.go") || !strings.Contains(notes, ix.Short()) {
		t.Errorf("notes do not name the failed file and the commit:\n%s", notes)
	}
}

// TestAtRevisionCleansUp: the temporary tree is removed from git's worktree
// list as soon as the index is built, the temporary index with Close, and a
// failed build leaves neither behind.
func TestAtRevisionCleansUp(t *testing.T) {
	root, _, _ := repoWithTwoCommits(t)
	tmp := t.TempDir()
	build := func(_ context.Context, tree string) (string, error) {
		p := filepath.Join(tree, "built.db")
		writeIndex(t, p, map[string]string{"old.go": model.ParseStatusOK})
		return p, nil
	}
	ix, err := Open(context.Background(), root, "HEAD~1", Options{Find: noSnapshot, Build: build, TempDir: tmp})
	if err != nil {
		t.Fatal(err)
	}
	if wt := git(t, root, "worktree", "list", "--porcelain"); strings.Count(wt, "worktree ") != 1 {
		t.Errorf("a temporary worktree is still registered after the build:\n%s", wt)
	}
	if err := ix.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if left := buildDirs(t, tmp); len(left) != 0 {
		t.Errorf("Close left %v in the temporary directory", left)
	}

	failing := func(context.Context, string) (string, error) { return "", errors.New("parser exploded") }
	if _, err := Open(context.Background(), root, "HEAD~1", Options{Find: noSnapshot, Build: failing, TempDir: tmp}); err == nil {
		t.Fatal("a failed build was not reported")
	}
	if wt := git(t, root, "worktree", "list", "--porcelain"); strings.Count(wt, "worktree ") != 1 {
		t.Errorf("a failed build left a worktree registered:\n%s", wt)
	}
	if left := buildDirs(t, tmp); len(left) != 0 {
		t.Errorf("a failed build left %v in the temporary directory", left)
	}
}

// buildDirs lists the --at build directories under tmp. The janitor's
// per-user owners directory beside them is shared by every claimed temporary
// directory and is not a build's to remove.
func buildDirs(t *testing.T, tmp string) []string {
	t.Helper()
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "graphlume-owners-") {
			continue
		}
		out = append(out, e.Name())
	}
	return out
}
