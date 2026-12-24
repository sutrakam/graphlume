package mcp

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// changesRepo is a repository holding the files seedChain indexes, with one
// commit, so the working tree can then differ from HEAD.
func changesRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, p := range []string{"svc/flow.go", "svc/store.go"} {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("package svc\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitInit(t, root)
	return root
}

func gitIn(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("git %v: %v: %s", args, err, out)
	}
}

// TestChangesWorktreeMode: head=WORKTREE reads what is edited and not yet
// committed, head=STAGED only what is staged, and HEAD neither.
func TestChangesWorktreeMode(t *testing.T) {
	parallelTest(t)
	root := changesRepo(t)
	if err := os.WriteFile(filepath.Join(root, "svc/flow.go"), []byte("package svc\n// edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "svc/store.go"), []byte("package svc\n// staged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "add", "svc/store.go")

	fs := newFullServer(t, seedChain, withRepoRoot(root))
	files := func(head string) string {
		args := map[string]any{"base": "HEAD", "kind": "file"}
		if head != "" {
			args["head"] = head
		}
		res := callTool(t, fs.sess, "changes", args)
		if res.IsError {
			t.Fatalf("head=%q: %s", head, resultText(res))
		}
		return resultText(res)
	}

	if got := files("HEAD"); strings.Contains(got, "svc/flow.go") || strings.Contains(got, "svc/store.go") {
		t.Errorf("head=HEAD must not list uncommitted files:\n%s", got)
	}
	work := files("WORKTREE")
	if !strings.Contains(work, "svc/flow.go") || !strings.Contains(work, "svc/store.go") {
		t.Errorf("head=WORKTREE must list the edited and the staged file:\n%s", work)
	}
	staged := files("staged")
	if strings.Contains(staged, "svc/flow.go") || !strings.Contains(staged, "svc/store.go") {
		t.Errorf("head=STAGED must list only the staged file:\n%s", staged)
	}
}

// TestStandardProfileHasChanges: changes and implementations are on the
// standard profile and reachable through the front door.
func TestStandardProfileHasChanges(t *testing.T) {
	parallelTest(t)
	_, standard := ProfileTools()
	have := map[string]bool{}
	for _, n := range standard {
		have[n] = true
	}
	for _, n := range []string{"changes", "implementations", "compress_diff"} {
		if !have[n] {
			t.Errorf("standard profile lacks %q: %v", n, standard)
		}
	}
	for _, n := range FullOnlyTools() {
		if n == "changes" || n == "implementations" {
			t.Errorf("%q is still full-only", n)
		}
	}
	if got := ProfileToolCount(config.MCPStandard); got != len(standard) {
		t.Errorf("ProfileToolCount(standard) = %d, want %d", got, len(standard))
	}
	for _, a := range []string{"changes", "implementations", "compress_diff"} {
		found := false
		for _, f := range frontdoorActions {
			found = found || f == a
		}
		if !found {
			t.Errorf("front door does not route %q", a)
		}
	}
}

// TestDiffAliasStillWorks: diff is the old name of compress_diff and answers
// the same for one release.
func TestDiffAliasStillWorks(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	diff := "diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -1,1 +1,2 @@\n package x\n+var y = 1\n"
	a := callTool(t, fs.sess, "compress_diff", map[string]any{"diff": diff})
	b := callTool(t, fs.sess, "diff", map[string]any{"diff": diff})
	if a.IsError || b.IsError {
		t.Fatalf("compress_diff: %s\ndiff: %s", resultText(a), resultText(b))
	}
	if withoutStanding(resultText(a)) != withoutStanding(resultText(b)) {
		t.Errorf("alias answers differently:\n%s\n---\n%s", resultText(a), resultText(b))
	}
	door := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	fd := callTool(t, door.sess, "graphlume", map[string]any{"action": "diff", "diff": diff})
	if fd.IsError {
		t.Errorf("front door action diff: %s", resultText(fd))
	}
}
