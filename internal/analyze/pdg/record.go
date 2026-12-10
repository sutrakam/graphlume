package pdg

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// The record `index --pdg` leaves in the index directory: that the analysis
// was asked for, and what it cost and skipped. The graphs themselves are not
// stored; an answer builds the one function it needs from the indexed text.

const (
	recordName    = "pdg.json"
	recordVersion = 1
	maxRecord     = 4 << 20
	// MaxSkipsListed bounds the skipped functions the record names.
	MaxSkipsListed = 200
)

// Skip names one function past its budget.
type Skip struct {
	File string `json:"file"`
	Func string `json:"func"`
	Line int    `json:"line"`
}

// Record is the content of pdg.json.
type Record struct {
	Version    int    `json:"version"`
	Run        int64  `json:"index_run"`
	Budget     int    `json:"budget"`
	Files      int    `json:"files"`
	Functions  int    `json:"functions"`
	Skipped    int    `json:"pdg_skipped"`
	Unread     int    `json:"files_unread,omitempty"`
	Nodes      int    `json:"nodes"`
	DurationMS int64  `json:"duration_ms"`
	SkippedAt  []Skip `json:"skipped_functions,omitempty"`
}

// RecordPath is where the record lives under indexDir.
func RecordPath(indexDir string) string { return filepath.Join(indexDir, recordName) }

// Load reads the record; ok is false when there is none (the analysis was
// never asked for) or it cannot be trusted.
func Load(indexDir string) (Record, bool) {
	p := RecordPath(indexDir)
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxRecord {
		return Record{}, false
	}
	b, err := os.ReadFile(p) //nolint:gosec // G304: a fixed name under the index directory, checked to be a regular file
	if err != nil {
		return Record{}, false
	}
	var r Record
	if err := json.Unmarshal(b, &r); err != nil || r.Version != recordVersion {
		return Record{}, false
	}
	return r, true
}

// Save writes the record atomically: a reader sees the previous record or
// this one, never part of either.
func Save(indexDir string, r Record) error {
	if fi, err := os.Lstat(indexDir); err != nil || !fi.IsDir() {
		return fmt.Errorf("pdg: %s is not a directory", indexDir)
	}
	r.Version = recordVersion
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(indexDir, ".pdg-*.json")
	if err != nil {
		return fmt.Errorf("pdg: write: %w", err)
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("pdg: write: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, RecordPath(indexDir))
}

// Source is one indexed file the survey reads.
type Source struct {
	Path string
	Lang string
	// Text returns the file's indexed text; ok is false when the index
	// holds none (skipped or redacted).
	Text func(ctx context.Context) (string, bool, error)
}

// Survey analyses every file of a supported language and records the count
// of functions, the ones skipped and the time taken.
func Survey(ctx context.Context, run int64, files []Source, opts Options) (Record, error) {
	start := time.Now()
	r := Record{Run: run, Budget: opts.Budget}
	if r.Budget <= 0 {
		r.Budget = DefaultBudget
	}
	for _, f := range files {
		if !Supported(f.Lang) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return Record{}, err
		}
		text, ok, err := f.Text(ctx)
		if err != nil {
			return Record{}, err
		}
		if !ok {
			r.Unread++
			continue
		}
		res, err := Analyze(ctx, f.Lang, []byte(text), opts)
		if err != nil {
			if ctx.Err() != nil {
				return Record{}, ctx.Err()
			}
			r.Unread++
			continue
		}
		r.Files++
		for _, fn := range res.Funcs {
			r.Functions++
			r.Nodes += len(fn.Nodes)
			if fn.Skipped {
				r.Skipped++
				r.SkippedAt = append(r.SkippedAt, Skip{File: f.Path, Func: fn.Name, Line: fn.Line})
			}
		}
	}
	sort.SliceStable(r.SkippedAt, func(i, j int) bool {
		if r.SkippedAt[i].File != r.SkippedAt[j].File {
			return r.SkippedAt[i].File < r.SkippedAt[j].File
		}
		return r.SkippedAt[i].Line < r.SkippedAt[j].Line
	})
	if len(r.SkippedAt) > MaxSkipsListed {
		r.SkippedAt = r.SkippedAt[:MaxSkipsListed]
	}
	r.DurationMS = time.Since(start).Milliseconds()
	return r, nil
}
