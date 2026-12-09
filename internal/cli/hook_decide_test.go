package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/hookrouter"
)

// TestDecideMatchesTheCommandHook: the resident decision and the command
// hook's give the same answer for the same input.
func TestDecideMatchesTheCommandHook(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{"a.go": "package p\n\nfunc A() {}\n"})
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	g := &Global{Project: root, Quiet: true}
	in := hookrouter.Input{ToolName: "Read", CWD: root, ToolInput: map[string]any{"file_path": "a.go"}}
	resident := decidePreTool(context.Background(), g, in, nil, "")
	command, _ := preToolFromInput(context.Background(), g, in, time.Now().Add(hookWallLimit))
	if string(resident) != string(command) {
		t.Errorf("resident %s\ncommand %s", resident, command)
	}
}

// TestServedDecisionStaysInTheServedRepo: a server's caller names cwd, so a
// served decision answers only inside the served repository and never walks
// up from a caller's directory into another project.
func TestServedDecisionStaysInTheServedRepo(t *testing.T) {
	parallelTest(t)
	served := isolate(t)
	other := t.TempDir()
	for _, root := range []string{served, other} {
		if out, err := run(t, root, "init"); err != nil {
			t.Fatalf("init %s: %v\n%s", root, err, out)
		}
	}
	sub := filepath.Join(served, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	g := &Global{Quiet: true}
	bash := func(cwd string) hookrouter.Input {
		return hookrouter.Input{ToolName: "Bash", CWD: cwd, ToolInput: map[string]any{"command": "go test ./..."}}
	}
	ctx := context.Background()

	// Unpinned, the command hook follows cwd into the other project.
	if _, root, _, record := decidePreToolRecord(ctx, g, bash(other), nil, ""); root != other || !record {
		t.Fatalf("command hook: root %q record %v, want %q", root, record, other)
	}
	if answer, root, _, record := decidePreToolRecord(ctx, g, bash(other), nil, served); answer != nil || root != "" || record {
		t.Errorf("served decision answered for another project: root %q record %v answer %s", root, record, answer)
	}
	if _, root, _, _ := decidePreToolRecord(ctx, g, bash(sub), nil, served); root != served {
		t.Errorf("served decision from a folder of the repo: root %q, want %q", root, served)
	}
	if _, root, _, _ := decidePreToolRecord(ctx, g, bash(""), nil, served); root != served {
		t.Errorf("served decision with no cwd: root %q, want %q", root, served)
	}
}

func TestDirWithin(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	for dir, want := range map[string]bool{
		root:                                   true,
		filepath.Join(root, "a", "b"):          true,
		filepath.Dir(root):                     false,
		root + "-sibling":                      false,
		filepath.Join(root, "..", "elsewhere"): false,
		"relative":                             false,
	} {
		if got := dirWithin(dir, root); got != want {
			t.Errorf("dirWithin(%q) = %v, want %v", dir, got, want)
		}
	}
}

// A link inside root that leads out of it is outside, even for a folder below
// the link that does not exist yet.
func TestDirWithinRefusesALinkOut(t *testing.T) {
	parallelTest(t)
	root, outside := t.TempDir(), t.TempDir()
	link := filepath.Join(root, "out")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	for _, dir := range []string{link, filepath.Join(link, "not", "yet")} {
		if dirWithin(dir, root) {
			t.Errorf("dirWithin(%q) = true through a link out of the root", dir)
		}
	}
}
