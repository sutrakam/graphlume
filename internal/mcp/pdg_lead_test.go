package mcp

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/analyze/pdg"
)

// TestPDGSkippedFunctionLeadsUnknown pins that a function past the budget is
// framed as a non-answer through Reliability, so the first line opens with
// the UNKNOWN lead rather than carrying the word inside the summary.
func TestPDGSkippedFunctionLeadsUnknown(t *testing.T) {
	parallelTest(t)
	meta := t.TempDir()
	srv := pdgServer(t, meta)
	rec, ok := pdg.Load(meta)
	if !ok {
		t.Fatal("no pdg record")
	}
	rec.Budget = 2
	if err := pdg.Save(meta, rec); err != nil {
		t.Fatal(err)
	}
	sess := connectTo(t, srv)
	out := resultText(callTool(t, sess, "graphlume", map[string]any{"action": "gates", "path": "pkg/handle.go", "line": 7}))
	if !strings.HasPrefix(firstLine(out), "UNKNOWN — ") {
		t.Fatalf("first line %q, want the UNKNOWN lead\n%s", firstLine(out), out)
	}
}
