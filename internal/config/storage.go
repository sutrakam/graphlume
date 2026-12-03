package config

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// StorageUserConfig is the user-scoped storage: block.
//
// USER CONFIG ONLY. How this machine's SQLite locks and syncs, and how an
// index is written and published, are properties of the machine and of the
// operator, never of a cloned repository: .graphlume.yml has no such key.
//
// Every field is off by default for one release (docs/rfc-review/README.md
// M18). A later task in the W2 plan adds the publish and checkpoint fields.
type StorageUserConfig struct {
	// OFDLocking switches SQLite's database-file locks to Linux Open File
	// Description locks, which a stray close(2) elsewhere in the process
	// cannot drop. Linux only; elsewhere it is reported and ignored.
	OFDLocking bool `yaml:"ofd_locking,omitempty"`

	// Fdatasync makes commits sync with fdatasync(2) instead of fsync(2).
	// Linux, FreeBSD, illumos and NetBSD; elsewhere reported and ignored.
	Fdatasync bool `yaml:"fdatasync,omitempty"`

	// CheckpointFullFsync turns on PRAGMA checkpoint_fullfsync on macOS, so
	// a WAL checkpoint is a real write barrier (F_FULLFSYNC) there.
	CheckpointFullFsync bool `yaml:"checkpoint_fullfsync,omitempty"`

	// ResolveBeforePublish makes a full index bind references (the passes
	// `graphlume resolve` runs, without the compiler ones) before it publishes
	// the new revision, so no reader ever sees it unbound.
	ResolveBeforePublish bool `yaml:"resolve_before_publish,omitempty"`

	// BulkCheckpoint is "auto" (default: SQLite checkpoints every 1000 WAL
	// pages) or "deferred": a first build turns automatic checkpoints off
	// and checkpoints once, truncating the WAL, after its indexes are built.
	BulkCheckpoint string `yaml:"bulk_checkpoint,omitempty"`

	// Publish is "atomic" (default: the old revision is deleted in the
	// publishing transaction) or "flip": publishing only flips which
	// revision is current, and the old one is deleted afterwards in short
	// transactions.
	Publish string `yaml:"publish,omitempty"`

	// BatchMaxAge, a Go duration such as "250ms", makes a write batch commit
	// when it has been open that long even if it is not full, so a slow
	// producer cannot hold the write lock (and grow the WAL) for as long as
	// it takes to fill a batch. Unset or "0" keeps today's behaviour.
	BatchMaxAge string `yaml:"batch_max_age,omitempty"`

	// FileText is "inline" (default: files_fts stores each file's text next
	// to its index) or "compressed": the next `graphlume index` rebuilds
	// files_fts without its text copy and keeps each file's text once,
	// compressed, in file_text. The index shrinks by about a quarter on source
	// code. The layout is a property of the index file and stays when this is
	// switched back; there is no way back short of deleting the index.
	FileText string `yaml:"file_text,omitempty"`
}

// BatchMaxAgeDuration is BatchMaxAge as a duration; 0 when unset or invalid
// (Validate reports an invalid one).
func (s StorageUserConfig) BatchMaxAgeDuration() time.Duration {
	d, err := time.ParseDuration(s.BatchMaxAge)
	if err != nil || d < 0 {
		return 0
	}
	return d
}

// Validate reports a storage: value that is not one of the documented ones.
func (s StorageUserConfig) Validate() error {
	switch s.BulkCheckpoint {
	case "", "auto", "deferred":
	default:
		return fmt.Errorf("storage.bulk_checkpoint: %q, want auto or deferred", s.BulkCheckpoint)
	}
	switch s.Publish {
	case "", "atomic", "flip":
	default:
		return fmt.Errorf("storage.publish: %q, want atomic or flip", s.Publish)
	}
	switch s.FileText {
	case "", "inline", "compressed":
	default:
		return fmt.Errorf("storage.file_text: %q, want inline or compressed", s.FileText)
	}
	if s.BatchMaxAge != "" {
		if d, err := time.ParseDuration(s.BatchMaxAge); err != nil || d < 0 {
			return fmt.Errorf("storage.batch_max_age: %q, want a duration such as 250ms", s.BatchMaxAge)
		}
	}
	return nil
}

// LoadStorageSettings reads the storage: block of the user config, then
// GRAPHLUME_SQLITE_OFD_LOCK and GRAPHLUME_SQLITE_FDATASYNC, which win.
//
// It never fails. It runs before any command and before the config is
// validated, so a user config that cannot be read gives the defaults here
// and is reported, as before, by the command's own config load.
func LoadStorageSettings() StorageUserConfig {
	var s StorageUserConfig
	if p, err := UserConfigPath(); err == nil {
		if uc, ok, err := loadUserConfig(p); err == nil && ok {
			s = uc.Storage
		}
	}
	if on, ok := envBool("GRAPHLUME_SQLITE_OFD_LOCK"); ok {
		s.OFDLocking = on
	}
	if on, ok := envBool("GRAPHLUME_SQLITE_FDATASYNC"); ok {
		s.Fdatasync = on
	}
	return s
}

// envBool reads a boolean environment variable. ok is false when it is unset,
// empty or not a recognised spelling.
func envBool(name string) (on, ok bool) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off":
		return false, true
	}
	return false, false
}
