package cli

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// Audit 11: a whole-file Read of a long indexed file, answered with its
// outline, runs (narrowed to the lines before the first definition), so
// Claude Code counts the file as read and a later Edit of it is accepted.
// Claude Code refuses an Edit of a file the session has not read, and a
// denied Read is not a read.
func TestPreToolReadOfALongFileThenEdit(t *testing.T) {
	parallelTest(t)
	root := hookProject(t)
	big := filepath.Join(root, "billing", "settle.go")
	a, ok := preToolUse(t, root, "Read", map[string]any{"file_path": big})
	if !ok || a.Hook.Decision != "" || a.Hook.Reason != "" {
		t.Fatalf("the Read was not let run with the outline: %+v", a)
	}
	if a.Hook.Input["file_path"] != big || a.Hook.Input["offset"] != float64(1) || a.Hook.Input["limit"] != float64(2) {
		t.Errorf("updatedInput %+v: want lines 1-2 (Settle starts at 3)", a.Hook.Input)
	}
	if !strings.Contains(a.Hook.Context, "3-305  function  func Settle() error") || !strings.Contains(a.Hook.Context, "offset=1 limit=305") {
		t.Errorf("additionalContext: %s", a.Hook.Context)
	}
	if a, ok := preToolUse(t, root, "Edit", map[string]any{"file_path": big, "old_string": "_ = 1\n", "new_string": "_ = 2\n"}); ok {
		t.Errorf("the Edit was answered: %+v", a)
	}
	// The agent asks again for the whole file: it is read whole.
	if a, ok := preToolUse(t, root, "Read", map[string]any{"file_path": big}); ok {
		t.Errorf("the second whole-file Read was answered: %+v", a)
	}
}

// Audit 11 and 14b: instruction files, notes, data, pictures, PDFs and
// notebooks are read whole, even long and indexed. A notebook is indexed for
// its Python, so the outline would otherwise answer for it.
func TestPreToolReadsInstructionsDataAndNotebooksWhole(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeHookProject(t, root)
	long := func(line string) string { return strings.Repeat(line, 400) }
	var nb strings.Builder
	nb.WriteString("{\n \"cells\": [\n  {\n   \"cell_type\": \"code\",\n   \"metadata\": {},\n   \"source\": [\n")
	for i := range 300 {
		fmt.Fprintf(&nb, "    \"def f%d(x):\\n\",\n    \"    return x\\n\",\n", i)
	}
	nb.WriteString("    \"pass\\n\"\n   ]\n  }\n ],\n \"metadata\": {},\n \"nbformat\": 4,\n \"nbformat_minor\": 5\n}\n")
	files := map[string]string{
		"go.mod":                          "module example.com/m\n\ngo 1.22\n",
		"AGENTS.md":                       "# Agents\n\n" + long("## Rule\n\nDo this.\n\n"),
		"CLAUDE.md":                       "# Claude\n\n" + long("## Rule\n\nDo that.\n\n"),
		".claude/skills/release/SKILL.md": "---\nname: release\ndescription: cut a release\n---\n\n" + long("## Step\n\nRun it.\n\n"),
		"docs/guide.md":                   "# Guide\n\n" + long("## Part\n\n```go\nfunc X() {}\n```\n\n"),
		"config/app.json":                 "{\n" + long("  \"k\": 1,\n") + "  \"z\": 1\n}\n",
		"config/app.yaml":                 long("key: value\n"),
		"notebooks/analysis.ipynb":        nb.String(),
		"img/logo.png":                    "\x89PNG\r\n\x1a\n" + long("\x00\x01\n"),
		"docs/spec.pdf":                   "%PDF-1.4\n" + long("1 0 obj\n"),
	}
	writeFiles(t, root, files)
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	for name := range files {
		if name == "go.mod" {
			continue
		}
		if a, ok := preToolUse(t, root, "Read", map[string]any{"file_path": filepath.Join(root, filepath.FromSlash(name))}); ok {
			t.Errorf("%s: %+v", name, a)
		}
	}
}
