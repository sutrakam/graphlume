package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestChangesReportsGrowingBreakage: when the code a worktree check reaches
// grows from one check to the next in a session, one line says so with both
// counts.
func TestChangesReportsGrowingBreakage(t *testing.T) {
	parallelTest(t)
	u := newSessionUsage()
	if line := u.noteReached(3); line != "" {
		t.Fatalf("the first check has nothing to compare with, got %q", line)
	}
	line := u.noteReached(11)
	if !strings.Contains(line, "3") || !strings.Contains(line, "11") {
		t.Errorf("the trend line must carry both counts, got %q", line)
	}
	if strings.Contains(line, "\n") {
		t.Errorf("the trend is one line, got %q", line)
	}
}

func TestNoTrendLineWhenShrinking(t *testing.T) {
	parallelTest(t)
	u := newSessionUsage()
	u.noteReached(11)
	if line := u.noteReached(3); line != "" {
		t.Errorf("a shrinking count produced %q", line)
	}
	if line := u.noteReached(3); line != "" {
		t.Errorf("an unchanged count produced %q", line)
	}
	// The baseline follows the latest check: 3 -> 5 is growth again.
	if line := u.noteReached(5); !strings.Contains(line, "3") || !strings.Contains(line, "5") {
		t.Errorf("growth after a shrink was not reported, got %q", line)
	}
}

func TestTrendIsPerSession(t *testing.T) {
	parallelTest(t)
	a, b := newSessionUsage(), newSessionUsage()
	a.noteReached(3)
	if line := b.noteReached(11); line != "" {
		t.Errorf("session b compared with session a's check: %q", line)
	}
	if line := a.noteReached(11); line == "" {
		t.Error("session a lost its own baseline")
	}
	var none *sessionUsage
	if line := none.noteReached(5); line != "" {
		t.Errorf("a call with no session produced %q", line)
	}

	// Through the tool: a session's first worktree check has no trend line,
	// and a committed range never feeds the trend.
	root := changesRepo(t)
	if err := os.WriteFile(filepath.Join(root, "svc/flow.go"), []byte("package svc\n// edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fs := newFullServer(t, seedChain, withRepoRoot(root))
	res := callTool(t, fs.sess, "changes", map[string]any{"base": "HEAD", "head": "WORKTREE"})
	if res.IsError {
		t.Fatal(resultText(res))
	}
	if strings.Contains(resultText(res), "since your previous worktree check") {
		t.Errorf("the first check carries a trend:\n%s", resultText(res))
	}
}
