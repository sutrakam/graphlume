package config

import (
	"fmt"
	"strings"
	"time"
)

// DefaultWatchMaxDefer is how long a background refresh waits for a low
// battery or a hot machine to recover when watch.max_defer is unset.
const DefaultWatchMaxDefer = 10 * time.Minute

// WatchUserConfig is the user-scoped watch: block.
//
// USER CONFIG ONLY: whether this machine is short of power is not something a
// repository can know or decide.
type WatchUserConfig struct {
	// MaxDefer is the longest the watcher holds back an index refresh while
	// the machine is on battery below 20% or under thermal pressure, as a
	// duration such as 10m. Unset keeps 10m; 0 never defers.
	MaxDefer string `yaml:"max_defer,omitempty"`
}

// MaxDeferDuration is watch.max_defer as a duration; an unset or invalid
// value keeps the default (validation rejects an invalid one at load).
func (w WatchUserConfig) MaxDeferDuration() time.Duration {
	v := strings.TrimSpace(w.MaxDefer)
	if v == "" {
		return DefaultWatchMaxDefer
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return DefaultWatchMaxDefer
	}
	return d
}

func (w WatchUserConfig) validate() error {
	v := strings.TrimSpace(w.MaxDefer)
	if v == "" || v == "0" {
		return nil
	}
	if d, err := time.ParseDuration(v); err != nil || d < 0 {
		return fmt.Errorf("watch.max_defer %q: want a duration such as 10m, or 0 to never defer", w.MaxDefer)
	}
	return nil
}
