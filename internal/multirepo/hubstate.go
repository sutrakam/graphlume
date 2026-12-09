package multirepo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/safefile"
)

// Hub state records which registered projects the GraphLume UI hub serves.
// The registry stays the one record of what exists; this file only lists the
// IDs a person attached, so it never disagrees with the registry about a
// project's paths.

const (
	// HubStateFileName is the hub's state file under ~/.graphlume.
	HubStateFileName = "hub.json"
	// HubStateLockFile serialises every read-modify-write of the state.
	HubStateLockFile = "hub.lock"
	// HubStateCurrentVersion is the schema version this binary writes.
	HubStateCurrentVersion = 1
)

// ErrHubStateNewer is returned for a state file written by a newer GraphLume.
var ErrHubStateNewer = errors.New("hub state was written by a newer GraphLume")

// HubState is the content of ~/.graphlume/hub.json.
type HubState struct {
	SchemaVersion int      `json:"schema_version"`
	UpdatedAt     string   `json:"updated_at"`
	Attached      []string `json:"attached"`
}

// HubStatePath returns the absolute path to ~/.graphlume/hub.json.
func HubStatePath(home string) string {
	return filepath.Join(home, GlobalRegistryDir, HubStateFileName)
}

func emptyHubState() *HubState {
	return &HubState{SchemaVersion: HubStateCurrentVersion, Attached: []string{}}
}

// LoadHubState reads the hub state. A missing file is an empty state; a file
// that does not parse is an error (MutateHubState replaces it); a newer schema
// is refused with ErrHubStateNewer.
func LoadHubState(home string) (*HubState, error) {
	path := HubStatePath(home)
	data, err := os.ReadFile(path) //nolint:gosec // G304: GraphLume's own state file under the user's home
	if errors.Is(err, os.ErrNotExist) {
		return emptyHubState(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("read hub state %s: %w", path, err)
	}
	var s HubState
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parse hub state %s: %w", path, err)
	}
	if s.SchemaVersion > HubStateCurrentVersion {
		return nil, fmt.Errorf("%w: %s is schema v%d, this binary reads up to v%d; upgrade graphlume",
			ErrHubStateNewer, path, s.SchemaVersion, HubStateCurrentVersion)
	}
	if s.SchemaVersion == 0 {
		s.SchemaVersion = HubStateCurrentVersion
	}
	if s.Attached == nil {
		s.Attached = []string{}
	}
	return &s, nil
}

// IsAttached reports whether id is attached.
func (s *HubState) IsAttached(id string) bool { return slices.Contains(s.Attached, id) }

// Attach adds id once, at the end: the last attached is the most recent.
// It reports whether the state changed.
func (s *HubState) Attach(id string) bool {
	if s.IsAttached(id) {
		return false
	}
	s.Attached = append(s.Attached, id)
	return true
}

// Detach removes id and reports whether the state changed.
func (s *HubState) Detach(id string) bool {
	i := slices.Index(s.Attached, id)
	if i < 0 {
		return false
	}
	s.Attached = slices.Delete(s.Attached, i, i+1)
	return true
}

// MutateHubState runs fn on the current state under hub.lock and saves the
// result atomically. A file that does not parse is replaced: it holds nothing
// the registry cannot rebuild, and refusing would leave the hub unusable. A
// file from a newer GraphLume is refused, never overwritten.
func MutateHubState(ctx context.Context, home string, fn func(*HubState) error) error {
	dir := filepath.Join(home, GlobalRegistryDir)
	if err := safefile.MkdirPrivate(dir); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	lock, err := acquireLock(ctx, filepath.Join(dir, HubStateLockFile), HubStatePath(home))
	if err != nil {
		return fmt.Errorf("hub state: %w", err)
	}
	defer func() { _ = lock.Unlock() }()

	s, err := LoadHubState(home)
	if errors.Is(err, ErrHubStateNewer) {
		return err
	}
	if err != nil {
		s = emptyHubState()
	}
	if err := fn(s); err != nil {
		return err
	}
	s.SchemaVersion = HubStateCurrentVersion
	s.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal hub state: %w", err)
	}
	if err := writeFileAtomic(dir, HubStatePath(home), data); err != nil {
		return fmt.Errorf("save hub state: %w", err)
	}
	return nil
}
