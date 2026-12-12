package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

// cleanJSONProject registers a project holding an index under a fake home.
func cleanJSONProject(t *testing.T) (home, projDir string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	projDir = t.TempDir()
	idx := filepath.Join(projDir, IndexDir)
	if err := os.MkdirAll(idx, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(idx, IndexFile), []byte("dummy"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = multirepo.RegisterProject(context.Background(), home, multirepo.ProjectEntry{
		ID: "proj", RootPath: projDir, DBPath: filepath.Join(idx, IndexFile),
	})
	return home, projDir
}

func runCleanJSON(t *testing.T, projDir string, args ...string) (string, error) {
	t.Helper()
	root := NewRoot()
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(append([]string{"--project", projDir, "--quiet", "--json", "clean"}, args...))
	err := root.ExecuteContext(context.Background())
	return out.String(), err
}

func TestCleanListJSON(t *testing.T) {
	_, projDir := cleanJSONProject(t)
	out, err := runCleanJSON(t, projDir, "--list")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Projects []map[string]any `json:"projects"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not one JSON document: %v\n%s", err, out)
	}
	if len(doc.Projects) != 1 || doc.Projects[0]["id"] == nil || doc.Projects[0]["path"] == nil || doc.Projects[0]["present"] == nil {
		t.Errorf("projects = %v", doc.Projects)
	}
}

func TestCleanDryRunJSON(t *testing.T) {
	_, projDir := cleanJSONProject(t)
	out, err := runCleanJSON(t, projDir, "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		DryRun   bool `json:"dry_run"`
		Projects []struct {
			Actions []struct{ Part, Text string } `json:"actions"`
		} `json:"projects"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not one JSON document: %v\n%s", err, out)
	}
	if !doc.DryRun || len(doc.Projects) != 1 || len(doc.Projects[0].Actions) == 0 {
		t.Errorf("doc = %+v", doc)
	}
	if _, err := os.Stat(filepath.Join(projDir, IndexDir)); err != nil {
		t.Errorf("dry run removed the index: %v", err)
	}
}

func TestCleanJSONRefusesARealCleanup(t *testing.T) {
	_, projDir := cleanJSONProject(t)
	_, err := runCleanJSON(t, projDir)
	if err == nil {
		t.Fatal("clean --json without a preview flag should be refused")
	}
	if _, serr := os.Stat(filepath.Join(projDir, IndexDir)); serr != nil {
		t.Errorf("refused cleanup still removed the index: %v", serr)
	}
}
