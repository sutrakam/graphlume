package store

import (
	"testing"
	"time"
)

// Each RESTART readers defeat holds the write lock for up to walGuardBusy, so
// the pause after defeats in a row grows, bounded, and a success resets it.
func TestWALGuardPauseGrowsWithDefeatsInARow(t *testing.T) {
	for _, c := range []struct {
		defeats int
		want    time.Duration
	}{{1, time.Second}, {2, 2 * time.Second}, {3, 4 * time.Second}, {5, 16 * time.Second}, {6, 30 * time.Second}, {100, 30 * time.Second}} {
		if got := walGuardPause(c.defeats); got != c.want {
			t.Errorf("walGuardPause(%d) = %v, want %v", c.defeats, got, c.want)
		}
	}
}
