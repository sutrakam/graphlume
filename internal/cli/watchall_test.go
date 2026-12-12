package cli

import (
	"math"
	"testing"
	"time"
)

// A repository that keeps failing is retried after 1 minute, then 5, then 30
// and stays at 30, not on every rescan.
func TestWatchAllBacksOffFailingRepo(t *testing.T) {
	t.Parallel()
	now := time.Unix(1_000_000, 0)
	b := newWatchBackoffs(func() time.Time { return now })
	for i, want := range []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 30 * time.Minute} {
		if got := b.fail("/r"); got != want {
			t.Fatalf("failure %d: wait %v, want %v", i+1, got, want)
		}
	}
	if _, waiting := b.waiting("/r"); !waiting {
		t.Fatal("not waiting right after a failure")
	}
	if _, waiting := b.waiting("/other"); waiting {
		t.Fatal("a repository that never failed is waiting")
	}
	now = now.Add(30*time.Minute + time.Second)
	if _, waiting := b.waiting("/r"); waiting {
		t.Fatal("still waiting after the back-off elapsed")
	}
	b.reset("/r")
	if got := b.fail("/r"); got != time.Minute {
		t.Fatalf("after a reset the wait is %v, want 1m", got)
	}
}

// The repositories share one open-file limit: their shares together stay
// inside the limit less the reserve, and when nothing is left a repository is
// refused (0), not given a share that fails at the kernel.
func TestDescriptorBudgetShared(t *testing.T) {
	t.Parallel()
	if got := descriptorBudget(1256, 4, 8192); got != 250 {
		t.Errorf("share of 1256 among 4 = %d, want 250", got)
	}
	if got := descriptorBudget(1_000_000, 2, 8192); got != 8192 {
		t.Errorf("a roomy limit is capped at the wanted %d, got %d", 8192, got)
	}
	if got := descriptorBudget(math.MaxUint64, 1, 8192); got != 8192 {
		t.Errorf("an unlimited limit gave %d, want the wanted %d", got, 8192)
	}
	if got := descriptorBudget(math.MaxUint64, 1, 0); got <= 0 {
		t.Errorf("an unlimited limit with no cap gave %d, want a positive share", got)
	}
	if got := descriptorBudget(256, 3, 8192); got != 0 {
		t.Errorf("limit equal to the reserve gave %d, want 0 (refused)", got)
	}
	if got := descriptorBudget(258, 8, 8192); got != 0 {
		t.Errorf("a limit too small for every repository gave %d, want 0", got)
	}
	for repos := 1; repos <= 12; repos++ {
		if total := descriptorBudget(4096, repos, 8192) * repos; total > 4096-watchAllDescriptorReserve {
			t.Errorf("%d repositories use %d, over the budget", repos, total)
		}
	}
}
