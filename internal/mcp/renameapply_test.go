package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/edit"
)

// renameFixture writes a.go and returns a server that may edit it, with the
// previewed sites of a rename of Old to Fresh.
func renameFixture(t *testing.T, allowEdits bool) (*Server, string, []RenameEdit) {
	t.Helper()
	root := t.TempDir()
	src := "package a\n\nfunc Old() {}\n\nfunc use() { Old() }\n"
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{deps: Deps{Config: config.Config{RepoRoot: root, AllowEdits: allowEdits}}}
	sites := []RenameEdit{{Path: "a.go", Line: 3}, {Path: "a.go", Line: 5}}
	return s, root, sites
}

func TestRenameApplyNeedsToken(t *testing.T) {
	parallelTest(t)
	s, root, sites := renameFixture(t, true)
	ctx := context.Background()

	if _, err := s.applyRenameToken(ctx, "", false); !errors.Is(err, errRenameTokenUnknown) {
		t.Fatalf("empty token: err = %v, want errRenameTokenUnknown", err)
	}
	if _, err := s.applyRenameToken(ctx, "deadbeef.00", false); !errors.Is(err, errRenameTokenUnknown) {
		t.Fatalf("forged token: err = %v, want errRenameTokenUnknown", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.go")); !strings.Contains(string(b), "func Old()") {
		t.Fatal("a refused apply wrote a file")
	}

	tok, note := s.grantRename(ctx, 0, "Old", "Fresh", sites, false)
	if tok == "" {
		t.Fatalf("no token for an editable plan: %s", note)
	}
	files, err := s.applyRenameToken(ctx, tok, false)
	if err != nil || len(files) != 1 || files[0] != "a.go" {
		t.Fatalf("apply with the token: files=%v err=%v", files, err)
	}
	b, _ := os.ReadFile(filepath.Join(root, "a.go"))
	if got := string(b); strings.Contains(got, "Old") || strings.Count(got, "Fresh") != 2 {
		t.Fatalf("exactly the planned sites should change, got:\n%s", got)
	}
}

func TestRenameApplyRefusesChangedFile(t *testing.T) {
	parallelTest(t)
	s, root, sites := renameFixture(t, true)
	ctx := context.Background()
	tok, note := s.grantRename(ctx, 0, "Old", "Fresh", sites, false)
	if tok == "" {
		t.Fatalf("no token: %s", note)
	}
	changed := "package a\n\nfunc Old() {}\n\nfunc use() { Old() } // edited since the preview\n"
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := s.applyRenameToken(ctx, tok, false)
	if !errors.Is(err, edit.ErrStale) {
		t.Fatalf("err = %v, want edit.ErrStale", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.go")); string(b) != changed {
		t.Fatal("a changed file was written anyway")
	}
}

func TestRenameTokenSingleUse(t *testing.T) {
	parallelTest(t)
	s, _, sites := renameFixture(t, true)
	ctx := context.Background()
	tok, _ := s.grantRename(ctx, 0, "Old", "Fresh", sites, false)
	if _, err := s.applyRenameToken(ctx, tok, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.applyRenameToken(ctx, tok, false); !errors.Is(err, errRenameTokenUnknown) {
		t.Fatalf("second use: err = %v, want errRenameTokenUnknown", err)
	}
}

func TestRenameTokenExpiresAfterFifteenMinutes(t *testing.T) {
	parallelTest(t)
	s, _, sites := renameFixture(t, true)
	now := time.Now()
	s.now = func() time.Time { return now }
	tok, _ := s.grantRename(context.Background(), 0, "Old", "Fresh", sites, false)
	now = now.Add(renameTokenLife + time.Second)
	if _, err := s.applyRenameToken(context.Background(), tok, false); !errors.Is(err, errRenameTokenExpired) {
		t.Fatalf("err = %v, want errRenameTokenExpired", err)
	}
}

func TestRenameReadOnlyGivesNoTokenAndRefusesApply(t *testing.T) {
	parallelTest(t)
	s, root, sites := renameFixture(t, false)
	tok, note := s.grantRename(context.Background(), 0, "Old", "Fresh", sites, false)
	if tok != "" || !strings.Contains(note, "Read-only") {
		t.Fatalf("read-only preview: tok=%q note=%q", tok, note)
	}
	if _, err := s.applyRenameToken(context.Background(), "x.y", false); !errors.Is(err, errRenameReadOnly) {
		t.Fatalf("err = %v, want errRenameReadOnly", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.go")); !strings.Contains(string(b), "func Old()") {
		t.Fatal("read-only mode wrote a file")
	}
}

func TestRenameRefusesHeuristicByDefault(t *testing.T) {
	parallelTest(t)
	s, root, sites := renameFixture(t, true)
	ctx := context.Background()
	tok, note := s.grantRename(ctx, 0, "Old", "Fresh", sites, true)
	if tok == "" {
		t.Fatalf("no token: %s", note)
	}
	if _, err := s.applyRenameToken(ctx, tok, false); !errors.Is(err, errRenameHeuristic) {
		t.Fatalf("err = %v, want errRenameHeuristic", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.go")); !strings.Contains(string(b), "func Old()") {
		t.Fatal("a refused heuristic apply wrote a file")
	}
	tok, _ = s.grantRename(ctx, 0, "Old", "Fresh", sites, true)
	if _, err := s.applyRenameToken(ctx, tok, true); err != nil {
		t.Fatalf("allow_heuristic apply: %v", err)
	}
}

func TestRenamePostconditionMismatchReported(t *testing.T) {
	s, root, sites := renameFixture(t, true)
	ctx := context.Background()
	orig, _ := os.ReadFile(filepath.Join(root, "a.go"))

	// An apply that matches its plan passes the check.
	tok, _ := s.grantRename(ctx, 0, "Old", "Fresh", sites, false)
	if _, err := s.applyRenameToken(ctx, tok, false); err != nil {
		t.Fatalf("matching apply: %v", err)
	}

	// A result that differs from the plan is reported and every file is
	// restored.
	if err := os.WriteFile(filepath.Join(root, "a.go"), orig, 0o644); err != nil {
		t.Fatal(err)
	}
	real := renamePostcheck
	renamePostcheck = func(map[string][]byte, map[string][]byte, renameGrant) []string {
		return []string{"a.go:9 changed but was not planned"}
	}
	defer func() { renamePostcheck = real }()
	tok, note := s.grantRename(ctx, 0, "Old", "Fresh", sites, false)
	if tok == "" {
		t.Fatalf("no token: %s", note)
	}
	_, err := s.applyRenameToken(ctx, tok, false)
	if !errors.Is(err, errRenameDelta) {
		t.Fatalf("err = %v, want errRenameDelta", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.go")); string(b) != string(orig) {
		t.Fatal("a failed apply left the files changed")
	}
}

func TestRenameDeltaFlagsUnplannedChange(t *testing.T) {
	parallelTest(t)
	gr := renameGrant{name: "Old", newName: "Fresh", edits: []edit.FileEdit{{Path: "a.go", Lines: map[int][]int{1: {-1}}}}}
	before := map[string][]byte{"a.go": []byte("Old()\nkeep\n")}
	if d := renameDelta(before, map[string][]byte{"a.go": []byte("Fresh()\nkeep\n")}, gr); len(d) != 0 {
		t.Fatalf("exact delta flagged: %v", d)
	}
	if d := renameDelta(before, map[string][]byte{"a.go": []byte("Fresh()\nchanged\n")}, gr); len(d) != 1 {
		t.Fatalf("unplanned change: %v", d)
	}
	if d := renameDelta(before, map[string][]byte{"a.go": []byte("Old()\nkeep\n")}, gr); len(d) != 1 {
		t.Fatalf("unrenamed planned line: %v", d)
	}
}
