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
	// GovernorSlots bounds how many background passes run at once on this
	// machine, across every repository. Zero is no bound.
	GovernorSlots int `yaml:"governor_slots,omitempty"`
	// BackgroundBulkRebuild lets a background update rebuild the index when
	// the change is large, instead of applying it in slices.
	BackgroundBulkRebuild bool `yaml:"background_bulk_rebuild,omitempty"`
}

// MaxGovernorSlots bounds freshness.governor_slots: more slots than this is a
// typo, not a machine.
const MaxGovernorSlots = 64
