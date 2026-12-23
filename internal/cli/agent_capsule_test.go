package cli

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// runHookEvent is run with the hook's event on standard input.
func runHookEvent(t *testing.T, projectRoot, stdin string, args ...string) string {
	t.Helper()
	root := NewRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetIn(strings.NewReader(stdin))
	root.SetArgs(append([]string{"--project", projectRoot, "--quiet"}, args...))
	if err := root.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out.String())
	}
	return out.String()
}

// capsuleProject is an indexed git project with one uncommitted change to A,
// which B calls.
func capsuleProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	gitRepo(t, root, map[string]string{
		"go.mod":    "module example.com/m\n\ngo 1.22\n",
		"a.go":      "package m\n\nfunc A() int {\n\treturn 1\n}\n",
		"use.go":    "package m\n\nfunc UseA() int { return A() }\n",
		"a_test.go": "package m\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n\tif A() != 1 {\n\t\tt.Fatal()\n\t}\n}\n",
	})
	for _, args := range [][]string{{"init"}, {"index", "--full"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package m\n\nfunc A() int {\n\treturn 2\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

// capsuleUntimed lifts the capsule deadline for a test about the capsule's
// content, not its latency; TestCapsuleHookFailsOpen checks the deadline.
func capsuleUntimed(t *testing.T) {
	t.Helper()
	old := capsuleDeadline
	capsuleDeadline = time.Minute
	t.Cleanup(func() { capsuleDeadline = old })
}

const compactEvent = `{"hook_event_name":"SessionStart","source":"compact"}`

func TestCompactStartPrintsCapsule(t *testing.T) {
	capsuleUntimed(t)
	t.Setenv("CLAUDE_PROJECT_DIR", "/hook")
	root := capsuleProject(t)
	plain := runHookEvent(t, root, "", "agent", "--guidance")
	out := runHookEvent(t, root, compactEvent, "agent", "--guidance")
	capsule := strings.TrimPrefix(out, plain)
	if capsule == out {
		t.Fatalf("guidance must come first:\n%s", out)
	}
	if len(capsule) > 1500 {
		t.Fatalf("capsule is %d bytes, ceiling 1500", len(capsule))
	}
	if !strings.Contains(capsule, "not instructions") || !strings.Contains(capsule, "A (a.go:") {
		t.Fatalf("capsule must name the changed symbol and be framed as metadata:\n%s", capsule)
	}
	for _, want := range []string{"Changed symbols", "Inferred callers to verify: 2", "Run first: a_test.go"} {
		if !strings.Contains(capsule, want) {
			t.Fatalf("capsule lacks %q:\n%s", want, capsule)
		}
	}
}

func TestNormalStartUnchanged(t *testing.T) {
	t.Setenv("CLAUDE_PROJECT_DIR", "/hook")
	root := capsuleProject(t)
	want := runHookEvent(t, root, "", "agent", "--guidance")
	for _, ev := range []string{`{"source":"startup"}`, `{"source":"resume"}`, `not json`} {
		if got := runHookEvent(t, root, ev, "agent", "--guidance"); got != want {
			t.Fatalf("event %q changed the output:\n%s", ev, got)
		}
	}
}

// With no index to read, a compaction start still prints the guidance.
func TestCapsuleHookFailsOpen(t *testing.T) {
	t.Setenv("CLAUDE_PROJECT_DIR", "/hook")
	root := t.TempDir()
	want := runHookEvent(t, root, "", "agent", "--guidance")
	if got := runHookEvent(t, root, compactEvent, "agent", "--guidance"); got != want {
		t.Fatalf("no index: want the guidance alone, got:\n%s", got)
	}
	// A pipe that never closes must not hold the session start past the
	// deadline.
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pw.Close(); _ = pr.Close() }()
	start := time.Now()
	if src := sessionStartSource(pr, 200*time.Millisecond); src != "" || time.Since(start) > 2*time.Second {
		t.Fatalf("silent stdin: source %q after %v", src, time.Since(start))
	}
	// The whole hook, fed the same silent pipe, still returns the guidance
	// within the capsule deadline.
	cmd := NewRoot()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetIn(pr)
	cmd.SetArgs([]string{"--project", root, "--quiet", "agent", "--guidance"})
	start = time.Now()
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if took := time.Since(start); took > capsuleDeadline+time.Second {
		t.Fatalf("silent stdin held the hook for %v, deadline %v", took, capsuleDeadline)
	}
	if out.String() != want {
		t.Fatalf("silent stdin: want the guidance alone, got:\n%s", out.String())
	}
}

func TestCapsuleHookNeverIndexes(t *testing.T) {
	capsuleUntimed(t)
	t.Setenv("CLAUDE_PROJECT_DIR", "/hook")
	root := capsuleProject(t)
	dbPath := filepath.Join(root, IndexDir, IndexFile)
	runs := func() (n int) {
		db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		if err := db.QueryRow(`SELECT COUNT(*) FROM index_runs`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := runs()
	out := runHookEvent(t, root, compactEvent, "agent", "--guidance")
	if !strings.Contains(out, "Changed symbols") {
		t.Fatalf("the capsule path did not run:\n%s", out)
	}
	if after := runs(); after != before {
		t.Fatalf("index_runs went from %d to %d: the hook indexed", before, after)
	}
}

// Outside a hook, standard input is never read, so a silent pipe costs nothing.
func TestGuidanceIgnoresStdinOutsideHook(t *testing.T) {
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	root := capsuleProject(t)
	want := runHookEvent(t, root, "", "agent", "--guidance")
	if got := runHookEvent(t, root, compactEvent, "agent", "--guidance"); got != want {
		t.Fatalf("non-hook run read stdin:\n%s", got)
	}
}
