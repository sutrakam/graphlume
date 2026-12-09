package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// scope goes through the MCP tool, so the global --json prints the
// structured answer (there is no local --json to shadow it) and the text
// carries the stable block.
func TestScopeCommandUsesTheTool(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeHookProject(t, root)
	for _, args := range [][]string{{"init"}, {"index", "--full"}, {"resolve", "--accuracy", "fast"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	out, err := run(t, root, "--json", "scope", "make ChargeCard retry on timeout")
	if err != nil {
		t.Fatalf("scope --json: %v\n%s", err, out)
	}
	var resp struct {
		Summary string `json:"summary"`
		Items   []struct {
			Kind string `json:"kind"`
			Path string `json:"path"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("scope --json is not JSON: %v\n%s", err, out)
	}
	if !strings.Contains(resp.Summary, "entry file(s)") || len(resp.Items) == 0 || resp.Items[0].Path != "billing/charge.go" {
		t.Fatalf("unexpected scope answer:\n%s", out)
	}
	if out, err := run(t, root, "scope", "--max-files", "99", "x"); err == nil {
		t.Fatalf("--max-files 99 was accepted:\n%s", out)
	}
}
