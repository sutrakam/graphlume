package pipeline

import (
	"context"
	"testing"
)

// A build change stamps the run and queues every file in one commit, then
// drains the queue. A pass killed between the two leaves the run stamped
// with the new build and the queue full; the next foreground pass, which no
// longer sees a build change, still owns that queue and drains it. The edit
// refresher's check (LeaveResolveQueue) leaves it to such a pass.
func TestAForegroundRefreshDrainsAQueueAKilledUpgradeLeft(t *testing.T) {
	ctx := context.Background()
	files := map[string]string{
		"a.go": "package p\n\nfunc A() { B() }\n",
		"b.go": "package p\n\nfunc B() {}\n",
	}
	h := newHarness(t, files)
	if _, err := Resolve(ctx, h.reg, h.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	// What the killed pass committed before it died.
	if err := h.reg.RestampAndQueueAll(ctx, h.runID, "next-build"); err != nil {
		t.Fatal(err)
	}

	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{RunningAs: "next-build", LeaveResolveQueue: true}); err != nil {
		t.Fatal(err)
	}
	if q, _, _ := h.reg.ResolveQueue(ctx, h.runID); len(q) == 0 {
		t.Error("the edit refresher's check drained the queue it leaves to a foreground pass")
	}

	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{RunningAs: "next-build"}); err != nil {
		t.Fatal(err)
	}
	q, owed, err := h.reg.ResolveQueue(ctx, h.runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(q) != 0 || owed.Any() {
		t.Errorf("queue %v, owed %+v after a foreground pass; want both empty", q, owed)
	}
	full := newHarness(t, files)
	if _, err := Resolve(ctx, full.reg, full.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	if a, b := h.edgeCount(), full.edgeCount(); a != b {
		t.Errorf("edges after the recovered upgrade = %d, fresh index = %d", a, b)
	}
}
