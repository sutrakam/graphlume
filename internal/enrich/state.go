// Package enrich keeps the state of background compiler enrichment: the
// indexers resolve leaves running after the graph is usable, and the
// progress, outcome and process every other command reads.
//
// The state lives in .graphlume/enrich/state.json. It is the only thing
// status, the MCP notes and `graphlume enrich` read, so it is written
// atomically (temporary file, fsync, rename) and read defensively: a missing
// or unreadable file is "no enrichment", never an error a command fails on.
//
// A repository can ship files under .graphlume/. Nothing here acts on the
// state alone: before a process is signalled, Owned checks that it is a
// GraphLume enricher (identity.go), so a pid planted in a cloned repository
// cannot direct a signal at anything else.
package enrich

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Phase is where an enrichment is.
type Phase string

const (
	PhaseRunning   Phase = "running"   // indexers running
	PhaseImporting Phase = "importing" // writing what they proved
	PhaseDone      Phase = "done"
	PhaseFailed    Phase = "failed"
	PhaseStopped   Phase = "stopped"
)

// Terminal reports whether p is an end state.
func (p Phase) Terminal() bool { return p == PhaseDone || p == PhaseFailed || p == PhaseStopped }

// Step is one project's compiler indexer.
type Step struct {
	Project string `json:"project"`
	Indexer string `json:"indexer"`
	// queued, running, done, reused, degraded (it ran, and under a tenth of
	// its definitions matched the index), skipped, failed
	Status string `json:"status"`
	Code   string `json:"code,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Diagnostic is the indexer's own first lines when it failed: "exited
	// 1" alone is a dead end, and the cause is usually in what it printed.
	Diagnostic []string `json:"diagnostic,omitempty"`
	Started    int64    `json:"started_unix,omitempty"`
	Finished   int64    `json:"finished_unix,omitempty"`
	// What the run cost, for finding why one project is slow: the files the
	// indexer covered, its peak memory, and how long the import took.
	Documents int64 `json:"documents,omitempty"`
	PeakRSS   int64 `json:"peak_rss_bytes,omitempty"`
	ImportMS  int64 `json:"import_ms,omitempty"`
	// What the import joined, for telling an indexer that saw little from a
	// join that matched little (root cause 6): the language, the indexer's
	// symbols matched to definitions and not, its relations left unresolved,
	// and the edges it wrote (inserted plus upgraded).
	Language            string `json:"language,omitempty"`
	SymbolsMatched      int    `json:"symbols_matched,omitempty"`
	SymbolsUnmatched    int    `json:"symbols_unmatched,omitempty"`
	RelationsUnresolved int    `json:"relations_unresolved,omitempty"`
	EdgesWritten        int    `json:"edges_written,omitempty"`
}

// State is the content of state.json.
type State struct {
	Version       int    `json:"version"`
	PID           int    `json:"pid"`
	Executable    string `json:"executable"`
	BinaryVersion string `json:"binary_version"`
	Started       int64  `json:"started_unix"`
	Heartbeat     int64  `json:"heartbeat_unix"`
	Finished      int64  `json:"finished_unix,omitempty"`
	BaseRun       int64  `json:"base_run"`
	Phase         Phase  `json:"phase"`
	Steps         []Step `json:"steps"`
	// Changed is how many files changed while the indexers ran; their
	// projects run again.
	Changed int    `json:"changed,omitempty"`
	Error   string `json:"error,omitempty"`
	// Announced is set once a command has told the user how a finished
	// enrichment ended, so it is said once.
	Announced bool `json:"announced,omitempty"`
	// Previous is how the enrichment this one replaced ended, read from the
	// state file when this one started: `enrich wait` reports it after the
	// state moved on to this run.
	Previous *Previous `json:"previous,omitempty"`
}

// Previous is the end of the enrichment a newer one replaced.
type Previous struct {
	PID      int    `json:"pid"`
	Started  int64  `json:"started_unix"`
	Finished int64  `json:"finished_unix,omitempty"`
	Phase    Phase  `json:"phase"`
	Error    string `json:"error,omitempty"`
	Failed   int    `json:"failed_indexers,omitempty"`
	Indexers int    `json:"indexers,omitempty"`
}

const stateVersion = 1

// Dir is the enrichment directory under an index directory (.graphlume).
func Dir(indexDir string) string { return filepath.Join(indexDir, "enrich") }

func statePath(indexDir string) string { return filepath.Join(Dir(indexDir), "state.json") }

// Load reads the state, or reports ok=false when there is none or it cannot
// be trusted (not a regular file, a symbolic link, unparseable).
func Load(indexDir string) (State, bool) {
	var s State
	p := statePath(indexDir)
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return s, false
	}
	b, err := os.ReadFile(p) //nolint:gosec // G304: a fixed name under the index directory, checked to be a regular file
	if err != nil || len(b) > 1<<20 {
		return s, false
	}
	if err := json.Unmarshal(b, &s); err != nil || s.Version != stateVersion {
		return State{}, false
	}
	return s, true
}

// Save writes the state atomically: a reader sees the previous state or this
// one, never part of either.
func Save(indexDir string, s State) error {
	dir := Dir(indexDir)
	if err := ensureDir(dir); err != nil {
		return err
	}
	s.Version = stateVersion
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".state-*.json")
	if err != nil {
		return fmt.Errorf("enrich: write state: %w", err)
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("enrich: write state: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, statePath(indexDir)); err != nil {
		return fmt.Errorf("enrich: write state: %w", err)
	}
	return nil
}

// ensureDir creates dir, refusing one that exists as anything but a real
// directory (a symbolic link shipped in a repository, say).
func ensureDir(dir string) error {
	fi, err := os.Lstat(dir)
	switch {
	case err == nil && fi.IsDir():
		return nil
	case err == nil:
		return fmt.Errorf("enrich: %s is not a directory", dir)
	case errors.Is(err, os.ErrNotExist):
		return os.MkdirAll(dir, 0o700)
	default:
		return err
	}
}

// Running reports whether s describes a live enrichment: not ended, and its
// process alive. A dead process with a running state was interrupted.
func (s State) Running() bool { return !s.Phase.Terminal() && s.PID > 0 && Alive(s.PID) }

// Interrupted reports a state left running by a process that is gone.
func (s State) Interrupted() bool { return !s.Phase.Terminal() && s.PID > 0 && !Alive(s.PID) }

// Done counts finished steps and all steps.
func (s State) Done() (done, total int) {
	for _, st := range s.Steps {
		switch st.Status {
		case "done", "reused", "degraded", "skipped", "failed":
			done++
		}
	}
	return done, len(s.Steps)
}

// Pending lists the projects whose compiler indexer has not finished.
func (s State) Pending() []string {
	var out []string
	for _, st := range s.Steps {
		if st.Status == "queued" || st.Status == "running" {
			out = append(out, st.Project)
		}
	}
	return out
}

// AsPrevious is how s ended, for the enrichment that replaces it. A state
// whose phase is not an end was left by a process that is gone.
func (s State) AsPrevious() *Previous {
	return &Previous{PID: s.PID, Started: s.Started, Finished: s.Finished, Phase: s.Phase,
		Error: s.Error, Failed: len(s.Failed()), Indexers: len(s.Steps)}
}

// Is reports whether s is the enrichment p describes: the same process,
// started at the same time.
func (s State) Is(pid int, started int64) bool { return s.PID == pid && s.Started == started }

// Failed lists the steps that failed.
func (s State) Failed() []Step {
	var out []Step
	for _, st := range s.Steps {
		if st.Status == "failed" {
			out = append(out, st)
		}
	}
	return out
}

// Now is the clock; tests replace it.
var Now = func() time.Time { return time.Now() }

// selfName is this binary's file name: an enricher is this program, so a
// renamed GraphLume is recognised by its own name, never by a name a state
// file supplies.
func selfName() string {
	exe, err := os.Executable()
	if err != nil {
		return "graphlume"
	}
	return filepath.Base(exe)
}
