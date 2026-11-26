package mcp

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestAuditSummaryLoopSpikePercentilesAndSessionFilter(t *testing.T) {
	salt := []byte("0123456789abcdef0123456789abcdef")
	h1 := ComputeArgHash(salt, "search", json.RawMessage(`{"query":"Login"}`))
	h2 := ComputeArgHash(salt, "explore", json.RawMessage(`{"name":"Foo"}`))
	base := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)

	lines := []AuditEvent{
		// 3 identical search calls within 5 minutes -> 1 loop, also 3 empty calls -> 1 failure streak
		{Time: base.Format(time.RFC3339), Session: "s1", Transport: "mcp", Tool: "search", ArgHash: h1, Outcome: "ok", Empty: true, DurationMS: 12, ResultBytes: 4000},
		{Time: base.Add(30 * time.Second).Format(time.RFC3339), Session: "s1", Transport: "mcp", Tool: "search", ArgHash: h1, Outcome: "ok", Empty: true, DurationMS: 20, ResultBytes: 4000},
		{Time: base.Add(60 * time.Second).Format(time.RFC3339), Session: "s1", Transport: "mcp", Tool: "search", ArgHash: h1, Outcome: "ok", Empty: true, DurationMS: 45, ResultBytes: 4000},
		// 1 token spike (>= 8000 tokens -> >= 32000 bytes) + large explore avg (>12KB)
		{Time: base.Add(90 * time.Second).Format(time.RFC3339), Session: "s1", Transport: "mcp", Tool: "explore", ArgHash: h2, Outcome: "ok", DurationMS: 120, ResultBytes: 40000, CitedFiles: 2, CitedFileBytes: 120000},
		// Another session s2 that should be excluded when filtering by s1
		{Time: base.Add(120 * time.Second).Format(time.RFC3339), Session: "s2", Transport: "mcp", Tool: "symbol", Outcome: "ok", DurationMS: 5, ResultBytes: 800},
	}

	var buf strings.Builder
	for _, ev := range lines {
		b, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}

	sum, err := SummarizeAudit(strings.NewReader(buf.String()), AuditSummaryOptions{Session: "s1"})
	if err != nil {
		t.Fatalf("SummarizeAudit: %v", err)
	}
	if sum.Calls != 4 {
		t.Fatalf("expected 4 calls in session s1, got %d", sum.Calls)
	}
	if sum.LoopCount != 1 {
		t.Fatalf("expected LoopCount=1, got %d", sum.LoopCount)
	}
	if sum.FailureStreakCount != 1 {
		t.Fatalf("expected FailureStreakCount=1, got %d", sum.FailureStreakCount)
	}
	if sum.TokenSpikeCount != 1 {
		t.Fatalf("expected TokenSpikeCount=1, got %d", sum.TokenSpikeCount)
	}
	if len(sum.Recommendations) == 0 {
		t.Fatalf("expected deterministic recommendations, got none")
	}
	for _, tg := range sum.Tools {
		if tg.Name == "search" && tg.P50MS == 0 {
			t.Fatalf("expected non-zero P50MS for search")
		}
	}
}
