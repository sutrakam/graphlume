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
// Every field but Publish is off by default for one release.
type StorageUserConfig struct {
	// OFDLocking switches SQLite's database-file locks to Linux Open File
	// Description locks, which a stray close(2) elsewhere in the process
	// cannot drop. Linux only; elsewhere it is reported and ignored.
	OFDLocking bool `yaml:"ofd_locking,omitempty"`

	// Fdatasync makes commits sync with fdatasync(2) instead of fsync(2).
	// Linux, FreeBSD, illumos and NetBSD; elsewhere reported and ignored.
	Fdatasync bool `yaml:"fdatasync,omitempty"`

	// Publish is "flip" (default): publishing only flips which revision is
	// current, and the old one is deleted afterwards in short transactions,
	// so the publishing transaction does not grow with the revision it
	// replaces. "atomic" deletes the old revision in the publishing
	// transaction, which then holds the write lock for as long as that
	// takes. See PublishFlip.
	Publish string `yaml:"publish,omitempty"`

	// BatchMaxAge, a Go duration such as "250ms", makes a write batch commit
	// when it has been open that long even if it is not full, so a slow
	// producer cannot hold the write lock (and grow the WAL) for as long as
	// it takes to fill a batch. Unset or "0" keeps today's behaviour.
	BatchMaxAge string `yaml:"batch_max_age,omitempty"`

	// FileText ("inline" or "compressed") is accepted for configs written for
	// earlier releases and changes nothing: every index keeps each file's text
	// once, zstd-compressed, in file_blobs, and files_fts keeps no copy
	// (migration 0032).
	FileText string `yaml:"file_text,omitempty"`

	// Shared (default on) keeps the indexes built for a repository's commits
	// in one store under ~/.graphlume/stores, shared by its worktrees and its
	// clones with the same origin, and starts a new checkout's index from
	// the nearest one. false keeps every index in its checkout only.
	// GRAPHLUME_SHARED_STORE wins over it.
	Shared *bool `yaml:"shared,omitempty"`

	// AllowNetworkFS keeps a project's index in its checkout even on a
	// network file system. Off (default), an index on one lives under
	// ~/.cache/graphlume/idx/<hash of the root>/ on this machine's disk,
	// where SQLite's locks and shared memory are reliable.
	AllowNetworkFS bool `yaml:"allow_network_fs,omitempty"`
}

// PublishFlip reports whether a new revision is published by a flip, the
// revision it replaces being removed afterwards: every setting but "atomic".
func (s StorageUserConfig) PublishFlip() bool { return s.Publish != "atomic" }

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

// IndexLocationUser is the index.location value that keeps the index of a
// shared checkout (read-only, or owned by another uid) under
// ~/.graphlume/stores instead of in the checkout.
const IndexLocationUser = "user"

// ValidIndexLocation reports whether v is a documented index.location value.
func ValidIndexLocation(v string) bool {
	switch v {
	case "", "checkout", IndexLocationUser:
		return true
	}
	return false
}

// LoadIndexLocation reads index.location from the user config. It never
// fails: an unreadable config or an unknown value gives "" (the checkout), and
// the command's own config load reports it.
func LoadIndexLocation() string {
	p, err := UserConfigPath()
	if err != nil {
		return ""
	}
	uc, ok, err := loadUserConfig(p)
	if err != nil || !ok {
		return ""
	}
	v := strings.TrimSpace(uc.Index.Location)
	if !ValidIndexLocation(v) {
		return ""
	}
	return v
}
