package mcp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// TestRenameSitesHaveColumns: a site whose line holds the identifier once
// carries its start and end byte columns (1-based, end exclusive); a line
// holding it twice names no column, because guessing one is how a rename
// corrupts code.
func TestRenameSitesHaveColumns(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	src := "package a\n\nfunc Old() {}\n\nfunc use() { Old() }\n\nfunc two() { Old(); Old() }\n\nfunc other() { OldName() }\n"
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{deps: Deps{Config: config.Config{RepoRoot: root}}}
	p := RenamePlan{
		Apply:      []RenameEdit{{Path: "a.go", Line: 5}, {Path: "a.go", Line: 7}, {Path: "a.go", Line: 9}},
		Definition: &RenameEdit{Path: "a.go", Line: 3},
	}
	s.fillSiteText(&p, "Old")

	if d := p.Definition; d.Col != 6 || d.EndCol != 9 {
		t.Errorf("definition columns = %d-%d, want 6-9", d.Col, d.EndCol)
	}
	if e := p.Apply[0]; e.Col != 14 || e.EndCol != 17 {
		t.Errorf("use site columns = %d-%d, want 14-17", e.Col, e.EndCol)
	}
	if e := p.Apply[1]; e.Col != 0 || e.EndCol != 0 {
		t.Errorf("a line with two occurrences must carry no column, got %d-%d", e.Col, e.EndCol)
	}
	if e := p.Apply[2]; e.Col != 0 || e.EndCol != 0 {
		t.Errorf("a longer name containing the identifier must carry no column, got %d-%d", e.Col, e.EndCol)
	}
}
