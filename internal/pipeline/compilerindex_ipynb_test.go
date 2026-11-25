package pipeline

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/notebook"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

const stagedNotebook = `{
 "cells": [
  {
   "cell_type": "code",
   "metadata": {},
   "source": [
    "def area(r):\n",
    "    return 3.14 * r * r"
   ]
  }
 ],
 "nbformat": 4
}`

// TestStageIpynbMirrorsMirrorsWhatTheGraphParsed: a mirror is written for a
// notebook the index holds in a Python project, with the converted text the
// graph was parsed from; nothing else is mirrored, and a user's file is never
// overwritten.
func TestStageIpynbMirrorsMirrorsWhatTheGraphParsed(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range []string{"ml/a.ipynb", "ml/big.ipynb", "ml/mine.ipynb", "web/b.ipynb", "ml/excluded.ipynb"} {
		write(rel, stagedNotebook)
	}
	write("ml/mine.ipynb.py", "# the user's own file\n")

	file := func(path, status string) model.File {
		return model.File{Path: path, Language: "python", ParseStatus: status}
	}
	files := []model.File{
		file("ml/a.ipynb", model.ParseStatusOK),
		file("ml/big.ipynb", model.ParseStatusSkipped), // over the size limit in the graph
		file("ml/mine.ipynb", model.ParseStatusOK),     // the mirror path is taken
		file("web/b.ipynb", model.ParseStatusOK),       // not in a Python project
		file("ml/train.py", model.ParseStatusOK),       // not a notebook
		// ml/excluded.ipynb is on disk but not in the index.
	}
	projects := []indexer.Project{{Dir: "ml", Language: indexer.LangPython}, {Dir: "web", Language: indexer.LangTypeScript}}

	got := stageIpynbMirrors(root, projects, files)
	want := filepath.Join(root, "ml", "a.ipynb.py")
	if len(got) != 1 || got[0] != want {
		t.Fatalf("mirrors = %v, want only %s", got, want)
	}
	body, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	if py, _ := notebook.ToPython([]byte(stagedNotebook)); string(body) != string(py) {
		t.Errorf("mirror is not the text the graph parsed:\n%s", body)
	}
	if mine, _ := os.ReadFile(filepath.Join(root, "ml", "mine.ipynb.py")); string(mine) != "# the user's own file\n" {
		t.Errorf("the user's file was overwritten: %q", mine)
	}
	for _, absent := range []string{"ml/big.ipynb.py", "web/b.ipynb.py", "ml/excluded.ipynb.py"} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(absent))); err == nil {
			t.Errorf("%s was written", absent)
		}
	}
}
