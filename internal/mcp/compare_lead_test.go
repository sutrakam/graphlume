package mcp

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/compat"
	"github.com/sutrakam/graphlume/internal/config"
)

// TestCompareAndCompatWithoutSnapshotsLeadUnknown pins that a shared store
// with no index for the commits is a non-answer on the first line.
func TestCompareAndCompatWithoutSnapshotsLeadUnknown(t *testing.T) {
	parallelTest(t)
	sess := contractServer(t, indexSeeded, config.MCPFrontdoor)
	for _, action := range []string{"compare", "compat"} {
		got := resultText(callTool(t, sess, "graphlume", map[string]any{"action": action, "name": "aaaaaaa", "query": "bbbbbbb"}))
		if !strings.HasPrefix(firstLine(got), "UNKNOWN") {
			t.Errorf("%s with no snapshots: first line %q, want UNKNOWN", action, firstLine(got))
		}
	}
}

// TestCompatFromIndexesNeverLeadsSafe pins that an index-only compat answer,
// on which the protobuf and SQL rules did not run, is INCOMPLETE and does not
// say SAFE.
func TestCompatFromIndexesNeverLeadsSafe(t *testing.T) {
	parallelTest(t)
	resp := compatResponse(compat.Report{Verdict: compat.Safe, Safe: 2}, "a", "b")
	if resp.Reliability == nil || resp.Reliability.Level != ReliabilityIncomplete {
		t.Fatalf("Reliability = %+v, want incomplete", resp.Reliability)
	}
	if strings.Contains(resp.Summary, "SAFE") {
		t.Errorf("summary claims SAFE: %q", resp.Summary)
	}
	if !strings.HasPrefix(resp.lead(), "INCOMPLETE") {
		t.Errorf("lead %q, want INCOMPLETE", resp.lead())
	}
	br := compatResponse(compat.Report{Verdict: compat.Breaking, Breaking: 1}, "a", "b")
	if !strings.Contains(br.Summary, "BREAKING") {
		t.Errorf("a break found must still be named: %q", br.Summary)
	}
}
