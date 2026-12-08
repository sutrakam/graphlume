package config

// FreshnessUserConfig is the user-scoped freshness: block.
//
// USER CONFIG ONLY. It decides how this machine's GraphLume processes share
// one index's write lock and the machine's CPU, which a repository has no say
// in: .graphlume.yml has no such key, and KnownFields refuses one.
//
// WriterLease and FairLock are on unless the user config sets them to false:
// with several agents and watchers on one machine they keep a writer from
// waiting behind another, and change no answer. AsyncRefresh stays off unless
// set to true: it answers a call before the edit check, so a call right after
// an edit GraphLume was not told about can describe the code before it.
type FreshnessUserConfig struct {
	// AsyncRefresh answers a tool call without waiting for the edit check:
	// one check runs at a time in the background, and a call waits for it
	// only briefly after the agent's own edit.
	AsyncRefresh *bool `yaml:"async_refresh,omitempty"`
	// WriterLease lets one serve per repository write the index; the others
	// leave hints for it and read.
	WriterLease *bool `yaml:"writer_lease,omitempty"`
	// FairLock makes writers that wait for reindex.lock take it in priority
	// order instead of whoever polls first.
	FairLock *bool `yaml:"fair_lock,omitempty"`
	// MaxWatchDirs bounds the directories watch (and serve's watcher) places
	// a watch on; 0 keeps watch.DefaultMaxWatchDirs. It is a machine setting,
	// not a repository one, because what it guards is this machine's
	// descriptor budget (inotify's max_user_watches, the open-file limit on
	// macOS): a user who has raised that budget raises this with it.
	MaxWatchDirs int `yaml:"max_watch_dirs,omitempty"`
}

// onUnlessFalse is a freshness key's value: unset is on.
func onUnlessFalse(b *bool) bool { return b == nil || *b }

// Async reports freshness.async_refresh (off unless set to true).
func (f FreshnessUserConfig) Async() bool { return f.AsyncRefresh != nil && *f.AsyncRefresh }

// Lease reports freshness.writer_lease (on unless set to false).
func (f FreshnessUserConfig) Lease() bool { return onUnlessFalse(f.WriterLease) }

// Fair reports freshness.fair_lock (on unless set to false).
func (f FreshnessUserConfig) Fair() bool { return onUnlessFalse(f.FairLock) }

// MaxMaxWatchDirs is the largest freshness.max_watch_dirs accepted. Past a
// million directories the watcher's start-up walk alone takes minutes and the
// budget it guards is spent on every platform's defaults, so a larger value
// is a typo, not a configuration.
const MaxMaxWatchDirs = 1_000_000
