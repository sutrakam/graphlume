package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/edit"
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
	s, root, sites := renameFixture(t, true)
	ctx := context.Background()

	if _, err := s.applyRenameToken(ctx, ""); !errors.Is(err, errRenameTokenUnknown) {
		t.Fatalf("empty token: err = %v, want errRenameTokenUnknown", err)
	}
	if _, err := s.applyRenameToken(ctx, "deadbeef.00"); !errors.Is(err, errRenameTokenUnknown) {
		t.Fatalf("forged token: err = %v, want errRenameTokenUnknown", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.go")); !strings.Contains(string(b), "func Old()") {
		t.Fatal("a refused apply wrote a file")
	}

	tok, note := s.grantRename(ctx, "Old", "Fresh", sites)
	if tok == "" {
		t.Fatalf("no token for an editable plan: %s", note)
	}
	files, err := s.applyRenameToken(ctx, tok)
	if err != nil || len(files) != 1 || files[0] != "a.go" {
		t.Fatalf("apply with the token: files=%v err=%v", files, err)
	}
	b, _ := os.ReadFile(filepath.Join(root, "a.go"))
	if got := string(b); strings.Contains(got, "Old") || strings.Count(got, "Fresh") != 2 {
		t.Fatalf("exactly the planned sites should change, got:\n%s", got)
	}
}

func TestRenameApplyRefusesChangedFile(t *testing.T) {
	s, root, sites := renameFixture(t, true)
	ctx := context.Background()
	tok, note := s.grantRename(ctx, "Old", "Fresh", sites)
	if tok == "" {
		t.Fatalf("no token: %s", note)
	}
	changed := "package a\n\nfunc Old() {}\n\nfunc use() { Old() } // edited since the preview\n"
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := s.applyRenameToken(ctx, tok)
	if !errors.Is(err, edit.ErrStale) {
		t.Fatalf("err = %v, want edit.ErrStale", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.go")); string(b) != changed {
		t.Fatal("a changed file was written anyway")
	}
}

func TestRenameTokenSingleUse(t *testing.T) {
	s, _, sites := renameFixture(t, true)
	ctx := context.Background()
	tok, _ := s.grantRename(ctx, "Old", "Fresh", sites)
	if _, err := s.applyRenameToken(ctx, tok); err != nil {
		t.Fatal(err)
	}
	if _, err := s.applyRenameToken(ctx, tok); !errors.Is(err, errRenameTokenUnknown) {
		t.Fatalf("second use: err = %v, want errRenameTokenUnknown", err)
	}
}

func TestRenameTokenExpiresAfterFifteenMinutes(t *testing.T) {
	s, _, sites := renameFixture(t, true)
	now := time.Now()
	s.now = func() time.Time { return now }
	tok, _ := s.grantRename(context.Background(), "Old", "Fresh", sites)
	now = now.Add(renameTokenLife + time.Second)
	if _, err := s.applyRenameToken(context.Background(), tok); !errors.Is(err, errRenameTokenExpired) {
		t.Fatalf("err = %v, want errRenameTokenExpired", err)
	}
}

func TestRenameReadOnlyGivesNoTokenAndRefusesApply(t *testing.T) {
	s, root, sites := renameFixture(t, false)
	tok, note := s.grantRename(context.Background(), "Old", "Fresh", sites)
	if tok != "" || !strings.Contains(note, "Read-only") {
		t.Fatalf("read-only preview: tok=%q note=%q", tok, note)
	}
	if _, err := s.applyRenameToken(context.Background(), "x.y"); !errors.Is(err, errRenameReadOnly) {
		t.Fatalf("err = %v, want errRenameReadOnly", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.go")); !strings.Contains(string(b), "func Old()") {
		t.Fatal("read-only mode wrote a file")
	}
}
