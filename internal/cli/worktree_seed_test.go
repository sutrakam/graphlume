package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/sharedstore"
)

// A worktree added on a branch 50 commits past a commit the shared store has
// an index of starts from that index when the post-checkout hook runs
// auto-index, and brings it up to the branch with one incremental update
// rather than a cold build. Its answers are a cold build's.
func TestWorktreeAddSeedsFromStore(t *testing.T) {
	isolateHome(t)
	t.Setenv(sharedstore.EnvShared, "")
	root := sharedStoreRepo(t)
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	base := strings.TrimSpace(gitRun(t, root, "rev-parse", "HEAD"))

	// Branch feature: 50 commits on base, each adding one file. One
	// fast-import run writes them; a commit per git run took 100 runs.
	var stream strings.Builder
	for i := range 50 {
		body := fmt.Sprintf("package main\n\nfunc F%02d() { helper() }\n", i)
		msg := fmt.Sprintf("c%d", i)
		fmt.Fprintf(&stream, "commit refs/heads/feature\ncommitter t <t@example.com> %d +0000\ndata %d\n%s\n", 1700000000+i, len(msg), msg)
		if i == 0 {
			fmt.Fprintf(&stream, "from %s\n", base)
		}
		fmt.Fprintf(&stream, "M 100644 inline f%02d.go\ndata %d\n%s\n", i, len(body), body)
	}
	imp := exec.Command("git", "-C", root, "fast-import", "--quiet")
	imp.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	imp.Stdin = strings.NewReader(stream.String())
	if out, err := imp.CombinedOutput(); err != nil {
		t.Fatalf("fast-import: %v\n%s", err, out)
	}

	// What the post-checkout hook of `git worktree add` runs in the new tree.
	wt := filepath.Join(t.TempDir(), "wt")
	gitRun(t, root, "worktree", "add", "-q", wt, "feature")
	if out, err := run(t, wt, "auto-index"); err != nil {
		t.Fatalf("auto-index: %v\n%s", err, out)
	}
	p, ok := sharedstore.ReadPointer(wt)
	if !ok || p.SeededFrom != base {
		t.Fatalf("the worktree was not seeded from %s: %+v", base, p)
	}
	logData, _ := os.ReadFile(filepath.Join(wt, IndexDir, "logs", "auto-index.log"))
	if !strings.Contains(string(logData), "shared store") || !strings.Contains(string(logData), "completed successfully") {
		t.Fatalf("auto-index did not start from the shared store and complete:\n%s", logData)
	}

	// One incremental update over the 50 files the branch added; a cold
	// build would report "Indexed" and run a full resolve after it.
	if lt := string(logData); !strings.Contains(lt, "Updated ") || strings.Contains(lt, "Indexed ") || !strings.Contains(lt, "Added:          50") {
		t.Fatalf("the seeded worktree was not brought up with one incremental update:\n%s", lt)
	}
	// The same branch built cold, with the store off.
	cold := filepath.Join(t.TempDir(), "cold")
	gitRun(t, root, "worktree", "add", "-q", "--detach", cold, "feature")
	t.Setenv(sharedstore.EnvShared, "off")
	if out, err := run(t, cold, "init", "--index"); err != nil {
		t.Fatalf("cold init: %v\n%s", err, out)
	}
	t.Setenv(sharedstore.EnvShared, "")

	for _, q := range [][]string{{"callers", "helper"}, {"callees", "F07"}, {"symbol", "F49"}, {"search", "F2"}} {
		got, gerr := run(t, wt, q...)
		want, werr := run(t, cold, q...)
		got = strings.ReplaceAll(got, wt, "<root>")
		want = strings.ReplaceAll(want, cold, "<root>")
		if gerr != nil || werr != nil || got != want {
			t.Errorf("%v: seeded (%v)\n%s\ncold (%v)\n%s", q, gerr, got, werr, want)
		}
	}
	if out, _ := run(t, wt, "callers", "helper"); !strings.Contains(out, "F49") {
		t.Errorf("the seeded worktree misses the branch's newest commit:\n%s", out)
	}
}
