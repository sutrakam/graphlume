package mcp

import (
	"strings"
	"testing"
	"time"
)

// The first bucket was ≤5 ms, so a 1 ms answer and a 5 ms one read the same.
// Warm answers are in that range; the histogram must resolve them.
func TestAuditPercentilesResolveOneAndTwoMilliseconds(t *testing.T) {
	parallelTest(t)
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	var evs []AuditEvent
	for i, ms := range []int64{0, 1, 1, 1, 1, 1, 1, 1, 2, 4} {
		evs = append(evs, AuditEvent{Time: base.Add(time.Duration(i) * time.Second).Format(time.RFC3339),
			Session: "s", Transport: "mcp", Tool: "explore", Outcome: "ok", DurationMS: ms})
	}
	sum, err := SummarizeAudit(strings.NewReader(auditLog(t, evs)), AuditSummaryOptions{Session: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Tools) != 1 {
		t.Fatalf("tools: %+v", sum.Tools)
	}
	got := sum.Tools[0]
	if got.P50MS != 1 || got.P95MS != 5 || got.P99MS != 5 {
		t.Fatalf("p50/p95/p99 = %d/%d/%d, want 1/5/5", got.P50MS, got.P95MS, got.P99MS)
	}
}

func TestLatencyBucketBoundsAscend(t *testing.T) {
	parallelTest(t)
	prev := int64(0)
	for i, b := range latencyBucketBounds[:latencyBuckets-1] {
		if b <= prev {
			t.Fatalf("bound %d = %d not above %d", i, b, prev)
		}
		prev = b
	}
	if latencyBucketBounds[0] != 1 || latencyBucketBounds[1] != 2 || latencyBucketBounds[latencyBuckets-1] != -1 {
		t.Fatalf("bounds = %v", latencyBucketBounds)
	}
}
