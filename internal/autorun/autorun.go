// Package autorun records the outcome of the last automatic re-index: the
// background pass a git hook starts with `graphlume auto-index`.
//
// A hook's run has no terminal. Without this record a failed pass was visible
// only in .graphlume/logs/auto-index.log, which nobody reads, so `status` and
// an agent's provenance kept describing an index that had silently stopped
// updating. The record is one small file beside the index, written by the
// pass and read by `status` and the MCP server.
package autorun

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/safefile"
)

// FileName is the record's name inside the .graphlume directory.
const FileName = "reindex.status"

// Run is the outcome of one automatic pass.
type Run struct {
	// At is when the pass started, RFC3339.
	At string `json:"at"`
	// DurationMS is how long it took.
	DurationMS int64 `json:"duration_ms"`
	// OK is true when both the index and the resolve step succeeded.
	OK bool `json:"ok"`
	// Error is the failure, empty when OK.
	Error string `json:"error,omitempty"`
	// Partial is set when the pass stopped at its time budget with work
	// left; Remaining is how many changed files it left for the next pass.
	// A partial pass is not OK: the index is still behind the tree.
	Partial   bool  `json:"partial,omitempty"`
	Remaining int64 `json:"remaining,omitempty"`
}

// Write records a pass. Best effort by design: the pass already happened, and
// failing to note it must not fail the hook.
func Write(metaDir string, started time.Time, took time.Duration, failure error) error {
	return WriteOutcome(metaDir, started, took, failure, 0)
}

// WriteOutcome records a pass: ok, failed (failure), or partial (no failure,
// remaining > 0).
func WriteOutcome(metaDir string, started time.Time, took time.Duration, failure error, remaining int64) error {
	status := "ok"
	switch {
	case failure != nil:
		status = strings.ReplaceAll(failure.Error(), "\n", " ")
	case remaining > 0:
		status = "partial"
	}
	body := fmt.Sprintf("timestamp=%s\nduration_ms=%d\nstatus=%s\nremaining=%d\n",
		started.Format(time.RFC3339), took.Milliseconds(), status, remaining)
	return safefile.WriteAtomic(filepath.Join(metaDir, FileName), []byte(body), 0o600)
}

// Read returns the last recorded pass, or nil when none was ever recorded or
// the record cannot be read.
func Read(metaDir string) *Run {
	b, err := os.ReadFile(filepath.Clean(filepath.Join(metaDir, FileName)))
	if err != nil {
		return nil
	}
	var r Run
	var seen bool
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		switch k {
		case "timestamp":
			r.At, seen = v, true
		case "duration_ms":
			r.DurationMS, _ = strconv.ParseInt(v, 10, 64)
		case "status":
			switch v {
			case "ok":
				r.OK = true
			case "partial":
				r.Partial = true
			default:
				r.Error = v
			}
		case "remaining":
			r.Remaining, _ = strconv.ParseInt(v, 10, 64)
		}
	}
	if !seen {
		return nil
	}
	return &r
}

// SelfHealFile is the self-heal record's name inside the .graphlume directory.
const SelfHealFile = "self-heal.status"

// SelfHealInterval is the least time between two self-heals of one index. A
// file that keeps going bad (a failing disk, a process writing over it) is
// rebuilt once, then left failing so that status says so.
const SelfHealInterval = 24 * time.Hour

// SelfHeal is the last time a background pass found the index damaged, set
// it aside and rebuilt it.
type SelfHeal struct {
	// At is when the damaged index was set aside, RFC3339.
	At string `json:"at"`
	// Detail says where the damaged file went and why.
	Detail string `json:"detail"`
}

// WriteSelfHeal records a self-heal. It replaces the previous record.
func WriteSelfHeal(metaDir string, at time.Time, detail string) error {
	body := fmt.Sprintf("timestamp=%s\ndetail=%s\n", at.UTC().Format(time.RFC3339), strings.ReplaceAll(detail, "\n", " "))
	return safefile.WriteAtomic(filepath.Join(metaDir, SelfHealFile), []byte(body), 0o600)
}

// ReadSelfHeal returns the last self-heal, or nil when there was none or the
// record cannot be read.
func ReadSelfHeal(metaDir string) *SelfHeal {
	b, err := os.ReadFile(filepath.Clean(filepath.Join(metaDir, SelfHealFile)))
	if err != nil {
		return nil
	}
	var h SelfHeal
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		switch k {
		case "timestamp":
			h.At = v
		case "detail":
			h.Detail = v
		}
	}
	if h.At == "" {
		return nil
	}
	return &h
}

// SelfHealDue reports whether a damaged index may be set aside and rebuilt
// now: no self-heal is recorded within SelfHealInterval of now. A record
// whose time cannot be read does not hold one back.
func SelfHealDue(metaDir string, now time.Time) bool {
	h := ReadSelfHeal(metaDir)
	if h == nil {
		return true
	}
	at, err := time.Parse(time.RFC3339, h.At)
	if err != nil {
		return true
	}
	return now.Sub(at) >= SelfHealInterval
}
