package config

import (
	"testing"
	"time"
)

func TestWatchMaxDefer(t *testing.T) {
	for in, want := range map[string]time.Duration{"": 10 * time.Minute, "3m": 3 * time.Minute, "0": 0, "bogus": 10 * time.Minute} {
		if got := (WatchUserConfig{MaxDefer: in}).MaxDeferDuration(); got != want {
			t.Errorf("%q: %v want %v", in, got, want)
		}
	}
	if (WatchUserConfig{MaxDefer: "soon"}).validate() == nil || (WatchUserConfig{MaxDefer: "-1m"}).validate() == nil {
		t.Error("invalid max_defer accepted")
	}
	if (WatchUserConfig{MaxDefer: "0"}).validate() != nil || (WatchUserConfig{MaxDefer: "15m"}).validate() != nil {
		t.Error("valid max_defer rejected")
	}
}
