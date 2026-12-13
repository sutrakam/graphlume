package mcp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// historyRepo makes a repository with three commits on a.go: the first adds
// two functions, the second edits Target, the third edits only Other.
func historyRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=Ada", "GIT_AUTHOR_EMAIL=ada@example.com",
			"GIT_COMMITTER_NAME=Ada", "GIT_COMMITTER_EMAIL=ada@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q")
	write("package a\n\nfunc Target() int {\n\treturn 1\n}\n\nfunc Other() int {\n\treturn 1\n}\n")
	run("add", ".")
	run("commit", "-q", "-m", "add both")
	write("package a\n\nfunc Target() int {\n\treturn 2\n}\n\nfunc Other() int {\n\treturn 1\n}\n")
	run("commit", "-q", "-am", "change target")
	write("package a\n\nfunc Target() int {\n\treturn 2\n}\n\nfunc Other() int {\n\treturn 9\n}\n")
	run("commit", "-q", "-am", "change other")
	return root
}

func TestSymbolHistory(t *testing.T) {
	parallelTest(t)
	root := historyRepo(t)
	got, err := symbolHistory(context.Background(), root, "a.go", 3, 5, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("Target's span was touched by 2 commits, got %d: %+v", len(got), got)
	}
	if got[0].Subject != "change target" || got[1].Subject != "add both" {
		t.Errorf("subjects = %q, %q; want newest first: change target, add both", got[0].Subject, got[1].Subject)
	}
	for _, c := range got {
		if len(c.Hash) < 7 || c.Author != "Ada" || c.Date == "" {
			t.Errorf("commit lacks hash, author or date: %+v", c)
		}
	}

	one, err := symbolHistory(context.Background(), root, "a.go", 3, 5, 1)
	if err != nil || len(one) != 1 || one[0].Subject != "change target" {
		t.Errorf("limit 1: got %+v err %v", one, err)
	}

	other, err := symbolHistory(context.Background(), root, "a.go", 7, 9, 10)
	if err != nil || len(other) != 2 || other[0].Subject != "change other" {
		t.Errorf("Other's history: got %+v err %v", other, err)
	}

	if _, err := symbolHistory(context.Background(), root, "../outside.go", 1, 2, 5); err == nil || !strings.Contains(err.Error(), "path") {
		t.Errorf("a path outside the repository must be refused, got %v", err)
	}
}
