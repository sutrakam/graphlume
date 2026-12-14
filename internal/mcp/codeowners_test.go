package mcp

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

func TestOwnersIncludesCodeowners(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".github"), 0o755); err != nil {
		t.Fatal(err)
	}
	co := "* @everyone\n/svc/ @svc-team @lead\n"
	if err := os.WriteFile(filepath.Join(root, ".github", "CODEOWNERS"), []byte(co), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.RepoRoot = root
	s := &Server{deps: Deps{Config: cfg}}

	resp := &Response{}
	s.attachCodeowners(resp, []string{"svc/a.go", "README.md"})
	want := []string{"@svc-team", "@lead", "@everyone"}
	if !reflect.DeepEqual(resp.Codeowners, want) || !reflect.DeepEqual(resp.RequiredReviewers, want) {
		t.Fatalf("codeowners %v required %v, want %v", resp.Codeowners, resp.RequiredReviewers, want)
	}

	// A token limited to README.md is not told who owns svc/.
	scoped := &Server{deps: Deps{Config: cfg, PathScope: []string{"README.md"}}}
	r3 := &Response{}
	scoped.attachCodeowners(r3, []string{"svc/a.go", "README.md"})
	if want := []string{"@everyone"}; !reflect.DeepEqual(r3.Codeowners, want) {
		t.Fatalf("scoped codeowners %v, want %v", r3.Codeowners, want)
	}

	none := &Server{deps: Deps{Config: config.Defaults()}}
	r2 := &Response{}
	none.attachCodeowners(r2, []string{"svc/a.go"})
	if r2.Codeowners != nil || len(r2.Notes) != 0 {
		t.Fatalf("no file must add nothing: %+v", r2)
	}
}
