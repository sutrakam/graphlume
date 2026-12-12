package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitRepo makes root a git repository holding files in one commit.
func gitRepo(t testing.TB, root string, files map[string]string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git on PATH")
	}
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false",
			"commit", "-q", "--no-verify", "-m", "base"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

type handoffJSON struct {
	Handoff struct {
		LineMapping    string   `json:"line_mapping"`
		ChangedFiles   []string `json:"changed_files"`
		ChangedSymbols []struct {
			Name   string `json:"name"`
			Change string `json:"change"`
		} `json:"changed_symbols"`
		Unresolved []string `json:"unresolved"`
		Caveats    []string `json:"caveats"`
	} `json:"handoff"`
}

func runHandoffJSON(t *testing.T, root string, args ...string) handoffJSON {
	t.Helper()
	out, err := run(t, root, append([]string{"handoff", "--json"}, args...)...)
	if err != nil {
		t.Fatalf("handoff: %v\n%s", err, out)
	}
	var h handoffJSON
	if err := json.Unmarshal([]byte(out), &h); err != nil {
		t.Fatalf("handoff --json: %v\n%s", err, out)
	}
	return h
}

// TestHandoffIndexOfUncommittedEditsIsNotAligned: an index built while the
// working tree has uncommitted edits holds the edited (new-side) line
// numbers, though it is stamped with HEAD. Mapping the diff's HEAD-side lines
// onto it named the wrong definition: deleting A reported B deleted.
func TestHandoffIndexOfUncommittedEditsIsNotAligned(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	gitRepo(t, root, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.22\n",
		"a.go":   "package m\n\nfunc A() int {\n\treturn 1\n}\n\nfunc B() int {\n\treturn 2\n}\n",
		"use.go": "package m\n\nfunc UseB() int { return B() }\n",
	})
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package m\n\nfunc B() int {\n\treturn 2\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index", "--full"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	h := runHandoffJSON(t, root)
	for _, s := range h.Handoff.ChangedSymbols {
		if s.Name == "B" {
			t.Fatalf("B is unchanged but was reported %s: %+v", s.Change, h.Handoff)
		}
	}
	if h.Handoff.LineMapping == "aligned" {
		t.Fatalf("the index read uncommitted edits, yet line mapping says aligned: %+v", h.Handoff)
	}
	if len(h.Handoff.ChangedFiles) != 1 || h.Handoff.ChangedFiles[0] != "modified a.go" {
		t.Fatalf("changed files = %v, want a.go listed", h.Handoff.ChangedFiles)
	}
	if !strings.Contains(strings.Join(h.Handoff.Unresolved, ","), "changed_symbols") {
		t.Fatalf("changed definitions must be marked unresolved: %v", h.Handoff.Unresolved)
	}

	// Committed, then re-indexed from the clean tree, the same kind of edit
	// maps: the index holds HEAD's lines.
	if out, err := exec.Command("git", "-C", root, "-c", "user.name=t", "-c", "user.email=t@example.com",
		"-c", "commit.gpgsign=false", "commit", "-q", "--no-verify", "-am", "drop A").CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, out)
	}
	if out, err := run(t, root, "index", "--full"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package m\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h = runHandoffJSON(t, root)
	if h.Handoff.LineMapping != "aligned" || len(h.Handoff.ChangedSymbols) != 1 ||
		h.Handoff.ChangedSymbols[0].Name != "B" || h.Handoff.ChangedSymbols[0].Change != "deleted" {
		t.Fatalf("clean index, B deleted: %+v", h.Handoff)
	}
}

// TestHandoffRemovedDashCommentKeepsTheFile: removing a Lua "-- comment"
// line puts "--- comment" in the diff body. It once overwrote the file's old
// path, so the file was "renamed" from the comment and M.bye's edit was lost.
func TestHandoffRemovedDashCommentKeepsTheFile(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	gitRepo(t, root, map[string]string{
		"m.lua": "local M = {}\n\n-- Greets a user.\nfunction M.greet(name)\n  return \"hi \" .. name\nend\n\n" +
			"function M.bye(name)\n  return \"bye \" .. name\nend\n\nreturn M\n",
	})
	for _, args := range [][]string{{"init"}, {"index", "--full"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "m.lua"), []byte("local M = {}\n\nfunction M.greet(name)\n  return \"hi \" .. name\nend\n\n"+
		"function M.bye(name)\n  return \"goodbye \" .. name\nend\n\nreturn M\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := runHandoffJSON(t, root)
	if len(h.Handoff.ChangedFiles) != 1 || h.Handoff.ChangedFiles[0] != "modified m.lua" {
		t.Fatalf("changed files = %v, want m.lua modified", h.Handoff.ChangedFiles)
	}
	if h.Handoff.LineMapping != "aligned" {
		t.Fatalf("line mapping = %q: %+v", h.Handoff.LineMapping, h.Handoff)
	}
	found := false
	for _, s := range h.Handoff.ChangedSymbols {
		found = found || strings.HasSuffix(s.Name, "bye")
	}
	if !found {
		t.Fatalf("M.bye was edited but is not reported: %+v", h.Handoff.ChangedSymbols)
	}
}
