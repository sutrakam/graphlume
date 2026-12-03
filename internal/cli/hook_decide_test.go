package cli

import (
	"context"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/hookrouter"
)

// TestDecideMatchesTheCommandHook: the resident decision and the command
// hook's give the same answer for the same input.
func TestDecideMatchesTheCommandHook(t *testing.T) {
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
	resident := decidePreTool(context.Background(), g, in, nil)
	command, _ := preToolFromInput(context.Background(), g, in, time.Now().Add(hookWallLimit))
	if string(resident) != string(command) {
		t.Errorf("resident %s\ncommand %s", resident, command)
	}
}
