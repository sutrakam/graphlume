package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These tests expose handoff defects found by the edge pass; they fail on
// this branch until the defects are fixed (see the edge findings).

func handoffNames(h handoffJSON, name string) bool {
	for _, s := range h.Handoff.ChangedSymbols {
		if s.Name == name {
			return true
		}
	}
	return false
}

func editHandle(t *testing.T, path string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := strings.Replace(string(b), "return 1", "return 2", 1)
	if out == string(b) {
		t.Fatal("edit did not apply")
	}
	if err := os.WriteFile(path, []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A user's git config is the user's: diff.mnemonicPrefix makes `git diff`
// print c/ and w/ instead of a/ and b/. Handoff then reads every modified
// file as a rename "c/x -> w/x" that is not in the index, and reports no
// changed definition with line mapping "aligned".
func TestEdgeHandoffSurvivesDiffMnemonicPrefix(t *testing.T) {
	root := isolate(t)
	gitRepo(t, root, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.22\n",
		"a.go":   "package m\n\nfunc Handle() int {\n\treturn 1\n}\n",
	})
	for _, args := range [][]string{{"init"}, {"index", "--full"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	editHandle(t, filepath.Join(root, "a.go"))
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, []byte("[diff]\n\tmnemonicPrefix = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	h := runHandoffJSON(t, root)
	if !handoffNames(h, "Handle") {
		t.Fatalf("with diff.mnemonicPrefix=true the edited Handle is not reported: files %v, mapping %s",
			h.Handoff.ChangedFiles, h.Handoff.LineMapping)
	}
}

// A project whose root is a subdirectory of its git repository (a monorepo
// service): git diff paths are relative to the repository top, index paths to
// the project root. Handoff compares them unrebased and says the edited file
// "is not in the index" and "no change touches an indexed definition".
func TestEdgeHandoffInASubdirectoryProject(t *testing.T) {
	// Sequential: under a loaded parallel run its handoff came back
	// line_mapping_unaligned once; alone it has not.
	top := isolate(t)
	gitRepo(t, top, map[string]string{
		"README.md":       "monorepo\n",
		"svc/go.mod":      "module example.com/svc\n\ngo 1.22\n",
		"svc/handle.go":   "package svc\n\nfunc Handle() int {\n\treturn 1\n}\n",
		"other/x/main.go": "package main\n\nfunc main() {}\n",
	})
	root := filepath.Join(top, "svc")
	for _, args := range [][]string{{"init"}, {"index", "--full"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	editHandle(t, filepath.Join(root, "handle.go"))
	h := runHandoffJSON(t, root)
	if !handoffNames(h, "Handle") {
		t.Fatalf("in a subdirectory project the edited Handle is not reported: files %v, mapping %s",
			h.Handoff.ChangedFiles, h.Handoff.LineMapping)
	}
}

// serve's check-edits (and watch) re-index an edited file, so the index then
// holds the working tree's lines. The edit must still be mapped, on the
// diff's new side, instead of leaving the capsule with no definitions.
func TestHandoffMapsAnEditTheIndexAlreadyHolds(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	gitRepo(t, root, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.22\n",
		"a.go":   "package m\n\nfunc Other() int {\n\treturn 0\n}\n\nfunc Handle() int {\n\treturn 1\n}\n",
	})
	for _, args := range [][]string{{"init"}, {"index", "--full"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	editHandle(t, filepath.Join(root, "a.go"))
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	h := runHandoffJSON(t, root)
	if h.Handoff.LineMapping != "aligned_to_working_tree" || !handoffNames(h, "Handle") || handoffNames(h, "Other") {
		t.Fatalf("an edit the index holds was not mapped: %+v", h.Handoff)
	}
}
