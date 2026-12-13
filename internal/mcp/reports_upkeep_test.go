package mcp

import (
	"strings"
	"testing"
)

func TestUpkeepSaysWhatKeepsTheIndexCurrent(t *testing.T) {
	parallelTest(t)
	f := &fakeReports{out: map[string]ReportOutput{
		"upkeep|json": {Stdout: []byte(`{"compiler_proof":{"present":true,"phase":"done","done":2,"total":2,"failed":0,"summary":"finished 3m ago, 2 of 2 indexers"},` +
			`"keep_current":{"mode":"hooks","hooks":{"post_commit":true,"post_merge":true,"post_checkout":true},"watchers":0},` +
			`"claude_code":{"mcp":{"status":"warn","detail":"GraphLume is not registered with Claude Code","remedy":"run 'graphlume install'"},"status_line":{"status":"warn"}},` +
			`"estate":{"configured":false,"members":0},"processes":[]}`)},
	}}
	fs := newFullServer(t, seedChain, withReports(f))
	out, text, isErr := reportResult(t, fs, "upkeep", map[string]any{})
	if isErr {
		t.Fatalf("upkeep failed:\n%s", text)
	}
	for _, want := range []string{"Compiler proof: finished 3m ago, 2 of 2 indexers.", "Kept current by git hooks.", "Claude Code: not registered.", "Estate: none configured."} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	if kc, _ := out["keep_current"].(map[string]any); kc["mode"] != "hooks" {
		t.Errorf("structured result is not the command's JSON: %v", out)
	}
	if c := f.jsonCall("upkeep"); c == nil {
		t.Errorf("upkeep did not run the command with --json: %v", f.calls)
	}
}
