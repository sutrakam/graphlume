package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestAuditSummaryLoopSpikePercentilesAndSessionFilter(t *testing.T) {
	parallelTest(t)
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

func auditLog(t *testing.T, evs []AuditEvent) string {
	t.Helper()
	var buf strings.Builder
	for _, ev := range evs {
		b, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	return buf.String()
}

// The loop detector forgets the least recently seen call when it is full,
// so a loop that starts after hundreds of distinct calls is still found.
func TestAuditLoopWindowEvictsTheLeastRecentCall(t *testing.T) {
	parallelTest(t)
	base := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	var evs []AuditEvent
	for i := 0; i < maxLoopKeys+50; i++ {
		evs = append(evs, AuditEvent{Time: base.Add(time.Duration(i) * time.Second).Format(time.RFC3339),
			Session: "s", Transport: "mcp", Tool: "search", ArgHash: fmt.Sprintf("h%04d", i), Outcome: "ok"})
	}
	late := base.Add(time.Hour)
	for i := 0; i < 3; i++ {
		evs = append(evs, AuditEvent{Time: late.Add(time.Duration(i) * time.Second).Format(time.RFC3339),
			Session: "s", Transport: "mcp", Tool: "symbol", ArgHash: "late", Outcome: "ok"})
	}
	sum, err := SummarizeAudit(strings.NewReader(auditLog(t, evs)), AuditSummaryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if sum.LoopCount != 1 {
		t.Fatalf("a loop after %d distinct calls was missed: LoopCount=%d", maxLoopKeys+50, sum.LoopCount)
	}

	l := newLRU[int](3)
	for _, k := range []string{"a", "b", "c"} {
		*l.get(k) = 1
	}
	l.get("a")      // a is now the most recent
	*l.get("d") = 1 // evicts b, the least recent
	if _, ok := l.entries["b"]; ok || len(l.entries) != 3 {
		t.Fatalf("LRU kept %v", l.entries)
	}
}

// TestLRUEvictsTheEmptyKey: "" is a real key (the Session of every stdio
// event), and it was also the scan's "nothing chosen yet" sentinel, so it
// was never evicted: some other key went instead, picked by map order, and
// the streak and loop counts varied from run to run.
func TestLRUEvictsTheEmptyKey(t *testing.T) {
	parallelTest(t)
	for run := 0; run < 50; run++ {
		l := newLRU[int](3)
		for _, k := range []string{"", "b", "c", "d"} {
			*l.get(k) = 1
		}
		if _, ok := l.entries[""]; ok {
			t.Fatalf("the least recent key \"\" was kept: %v", l.entries)
		}
		for _, k := range []string{"b", "c", "d"} {
			if _, ok := l.entries[k]; !ok {
				t.Fatalf("%q was evicted instead of the least recent key: %v", k, l.entries)
			}
		}
	}
}

// A failure streak is per session: another session's success between two
// failures does not break it, and another session's failures do not add to it.
func TestAuditFailureStreaksAreKeyedBySession(t *testing.T) {
	parallelTest(t)
	base := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	var evs []AuditEvent
	for i := 0; i < 3; i++ {
		evs = append(evs,
			AuditEvent{Time: base.Add(time.Duration(2*i) * time.Second).Format(time.RFC3339), Session: "s1", Transport: "mcp", Tool: "search", Outcome: "tool_error"},
			AuditEvent{Time: base.Add(time.Duration(2*i+1) * time.Second).Format(time.RFC3339), Session: "s2", Transport: "mcp", Tool: "symbol", Outcome: "ok"})
	}
	sum, err := SummarizeAudit(strings.NewReader(auditLog(t, evs)), AuditSummaryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if sum.FailureStreakCount != 1 {
		t.Fatalf("FailureStreakCount = %d, want 1 (three failures in s1, interleaved with s2's successes)", sum.FailureStreakCount)
	}
}

// Percentiles reach 60 s, and above that say so instead of reading 5000.
func TestAuditPercentilesReachSixtySecondsAndOverflow(t *testing.T) {
	parallelTest(t)
	base := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	var evs []AuditEvent
	for i, ms := range []int64{20000, 20000, 20000, 20000, 90000} {
		evs = append(evs, AuditEvent{Time: base.Add(time.Duration(i) * time.Second).Format(time.RFC3339),
			Session: "s", Transport: "mcp", Tool: "impact", Outcome: "ok", DurationMS: ms})
	}
	evs = append(evs, AuditEvent{Time: base.Format(time.RFC3339), Session: "other", Transport: "mcp", Tool: "impact", Outcome: "ok"})
	sum, err := SummarizeAudit(strings.NewReader(auditLog(t, evs)), AuditSummaryOptions{Session: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Tools) != 1 || sum.Tools[0].P50MS != 30000 || sum.Tools[0].P99MS != LatencyOverflowMS {
		t.Fatalf("percentiles: %+v", sum.Tools)
	}
	if sum.FilteredSession != 1 || sum.OutsideRange != 0 {
		t.Fatalf("filtered_session=%d outside_range=%d, want 1 and 0", sum.FilteredSession, sum.OutsideRange)
	}
}
