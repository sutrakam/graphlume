package config

import (
	"testing"
	"time"
)

// TestSyncIntervalDuration: sync.interval is how often serve --all --sync
// fetches each repository; unset is the default, 0 is webhook-only, and a
// value that is not a duration is refused.
func TestSyncIntervalDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{"": DefaultSyncInterval, "0": 0, "90s": 90 * time.Second} {
		c := Defaults()
		applyUser(&c, UserConfig{Sync: SyncUserConfig{Interval: in}})
		if err := c.Validate(); err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got := c.SyncIntervalDuration(); got != want {
			t.Errorf("%q: %v; want %v", in, got, want)
		}
	}
	for _, bad := range []string{"soon", "-1m", "1s"} {
		c := Defaults()
		applyUser(&c, UserConfig{Sync: SyncUserConfig{Interval: bad}})
		if err := c.Validate(); err == nil {
			t.Errorf("sync.interval %q accepted", bad)
		}
	}
}
