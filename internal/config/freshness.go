package config

// FreshnessUserConfig is the user-scoped freshness: block.
//
// USER CONFIG ONLY. It decides how this machine's GraphLume processes share
// one index's write lock and the machine's CPU, which a repository has no say
// in: .graphlume.yml has no such key, and KnownFields refuses one.
//
// Every key is off by default for one release (README M18), so each new
// behaviour is opt-in until the equivalence and soak gates have run on it.
type FreshnessUserConfig struct {
	// AsyncRefresh answers a tool call without waiting for the edit check:
	// one check runs at a time in the background, and a call waits for it
	// only briefly after the agent's own edit.
	AsyncRefresh bool `yaml:"async_refresh,omitempty"`
	// WriterLease lets one serve per repository write the index; the others
	// leave hints for it and read.
	WriterLease bool `yaml:"writer_lease,omitempty"`
	// FairLock makes writers that wait for reindex.lock take it in priority
	// order instead of whoever polls first.
	FairLock bool `yaml:"fair_lock,omitempty"`
	// MaxWatchDirs bounds the directories watch (and serve's watcher) places
	// a watch on; 0 keeps watch.DefaultMaxWatchDirs. It is a machine setting,
	// not a repository one, because what it guards is this machine's
	// descriptor budget (inotify's max_user_watches, the open-file limit on
	// macOS): a user who has raised that budget raises this with it.
	MaxWatchDirs int `yaml:"max_watch_dirs,omitempty"`
}

// MaxMaxWatchDirs is the largest freshness.max_watch_dirs accepted. Past a
// million directories the watcher's start-up walk alone takes minutes and the
// budget it guards is spent on every platform's defaults, so a larger value
// is a typo, not a configuration.
const MaxMaxWatchDirs = 1_000_000
