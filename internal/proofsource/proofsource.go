// Package proofsource records where an index's compiler proof came from when
// it was not computed on this machine: an index or compiler indexes pulled
// from a CI run, or a snapshot file. MCP answers, SARIF and
// `verify --local-proof-only` read it, so "exact" can say whose compiler
// proved it.
//
// The record lives in .graphlume/proof-source.json. It is written atomically
// and read defensively: a missing, oversized, symlinked or unparseable file is
// "no record", never an error. It labels proof and never raises a confidence.
package proofsource

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	fileName = "proof-source.json"
	version  = 1
	maxBytes = 64 << 10
)

// Origin is how the proof arrived.
type Origin string

const (
	OriginIndexPull Origin = "index-pull"    // graphlume index pull
	OriginSCIPPull  Origin = "scip-pull"     // graphlume scip pull
	OriginSnapshot  Origin = "snapshot-pull" // graphlume snapshot pull --from
)

// Record is the content of proof-source.json.
type Record struct {
	Version    int    `json:"version"`
	Origin     Origin `json:"origin"`
	Repo       string `json:"repo,omitempty"`
	Commit     string `json:"commit,omitempty"`
	ArtifactID int64  `json:"artifact_id,omitempty"`
	RunID      int64  `json:"run_id,omitempty"`
	RunPath    string `json:"run_path,omitempty"`
	Event      string `json:"event,omitempty"`
	Branch     string `json:"branch,omitempty"`
	// Digest is "sha256:<hex>" from the artifact listing, or "unavailable".
	Digest     string `json:"digest,omitempty"`
	Attested   bool   `json:"attested"`
	AttestNote string `json:"attestation_note,omitempty"`
	GHVersion  string `json:"gh_version,omitempty"`
	PulledUnix int64  `json:"pulled_unix"`
}

// Path is the record's file under indexDir (the .graphlume directory).
func Path(indexDir string) string { return filepath.Join(indexDir, fileName) }

// Label is the record in one line, for answers and reports.
func (r Record) Label() string {
	if r.Origin == OriginSnapshot {
		return "installed from a snapshot file and not checked against any CI run (pulled, unverified)"
	}
	what := "an index"
	if r.Origin == OriginSCIPPull {
		what = "compiler indexes"
	}
	var b strings.Builder
	b.WriteString("pulled from CI: " + what)
	if r.RunID > 0 {
		fmt.Fprintf(&b, " from run %d", r.RunID)
	}
	var where []string
	if r.RunPath != "" {
		where = append(where, r.RunPath)
	}
	switch {
	case r.Event != "" && r.Branch != "":
		where = append(where, r.Event+" on "+r.Branch)
	case r.Branch != "":
		where = append(where, "branch "+r.Branch)
	}
	if len(where) > 0 {
		b.WriteString(" (" + strings.Join(where, ", ") + ")")
	}
	if r.Repo != "" {
		b.WriteString(" in " + r.Repo)
	}
	if r.Commit != "" {
		c := r.Commit
		if len(c) > 12 {
			c = c[:12]
		}
		b.WriteString(" for commit " + c)
	}
	if r.Attested {
		b.WriteString(", attested")
	} else {
		b.WriteString(", not attested")
	}
	return b.String()
}

// Load reads the record, or reports ok=false when there is none or it cannot
// be trusted.
func Load(indexDir string) (Record, bool) {
	p := Path(indexDir)
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxBytes {
		return Record{}, false
	}
	b, err := os.ReadFile(p) //nolint:gosec // G304: a fixed name under the index directory, checked to be a regular file
	if err != nil {
		return Record{}, false
	}
	var r Record
	if err := json.Unmarshal(b, &r); err != nil || r.Version != version {
		return Record{}, false
	}
	return r, true
}

// Save writes the record atomically: a reader sees the previous record or
// this one, never part of either.
func Save(indexDir string, r Record) error {
	if fi, err := os.Lstat(indexDir); err != nil || !fi.IsDir() {
		return fmt.Errorf("proofsource: %s is not a directory", indexDir)
	}
	r.Version = version
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(indexDir, ".proof-source-*.json")
	if err != nil {
		return fmt.Errorf("proofsource: write: %w", err)
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("proofsource: write: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, Path(indexDir))
}

// Clear removes the record; no record is not an error.
func Clear(indexDir string) error {
	if err := os.Remove(Path(indexDir)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
