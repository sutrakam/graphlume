package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestTraceFileRecordsNestedPhases: --trace-file writes a Chrome trace whose
// phases sit inside the command's own span, and it is written even though
// nothing asked for JSON output.
func TestTraceFileRecordsNestedPhases(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"go.mod":  "module example.com/m\n\ngo 1.22\n",
		"main.go": "package main\n\nfunc helper() {}\n\nfunc main() { helper() }\n",
	})
	for _, c := range []string{"init", "index"} {
		if out, err := run(t, root, c); err != nil {
			t.Fatalf("%s: %v\n%s", c, err, out)
		}
	}
	trace := filepath.Join(t.TempDir(), "t.json")
	cmd := NewRoot()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--project", root, "--quiet", "--trace-file", trace, "resolve", "--accuracy", "fast"})
	if code := executeRoot(context.Background(), cmd, &out, &out); code != 0 {
		t.Fatalf("resolve exited %d\n%s", code, out.String())
	}
	b, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		TraceEvents []struct {
			Name string `json:"name"`
			Cat  string `json:"cat"`
			Ph   string `json:"ph"`
			TS   int64  `json:"ts"`
			Dur  int64  `json:"dur"`
		} `json:"traceEvents"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, b)
	}
	if len(doc.TraceEvents) < 2 || doc.TraceEvents[0].Cat != "command" {
		t.Fatalf("want the command span first and phases after it, got %+v", doc.TraceEvents)
	}
	whole := doc.TraceEvents[0]
	seen := map[string]bool{}
	for _, e := range doc.TraceEvents[1:] {
		seen[e.Name] = true
		if e.Ph != "X" || e.TS < whole.TS || e.TS+e.Dur > whole.TS+whole.Dur {
			t.Errorf("phase %q (%d+%d) is not inside the command (%d+%d)", e.Name, e.TS, e.Dur, whole.TS, whole.Dur)
		}
	}
	for _, want := range []string{"wait for the index lock", "bind references", "count edges"} {
		if !seen[want] {
			t.Errorf("no %q phase in %v", want, seen)
		}
	}
}
