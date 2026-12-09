package semantic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// JobFile is the embedding job's progress file, in the index directory
// (.graphlume/). It says how far the vectors of the committed index are:
// search reports itself degraded while it is unfinished, `semantic status`
// shows it, and `semantic embed` resumes from what the index holds.
const JobFile = "embed-job.json"

// The states of an embedding job.
const (
	// JobPending: the graph is committed and the job has not started.
	JobPending = "pending"
	// JobRunning: the job has embedded part of the index. A job that was
	// killed stays running here; the next one resumes it.
	JobRunning = "running"
	// JobDone: every eligible symbol of RunID has its vector.
	JobDone = "done"
)

// JobProgress is the content of the progress file.
type JobProgress struct {
	// RunID is the index revision the counts describe.
	RunID int64 `json:"run_id"`
	// Total is the symbols to embed (within the cap); Done how many hold a
	// vector.
	Total int `json:"total"`
	Done  int `json:"done"`
	// State is JobPending, JobRunning or JobDone.
	State string `json:"state"`
	// PID is the process that last wrote the file.
	PID     int       `json:"pid,omitempty"`
	Updated time.Time `json:"updated"`
}

// Finished reports whether the job is done.
func (p JobProgress) Finished() bool { return p.State == JobDone }

// Percent is how much of the job is done, rounded down. An unfinished job
// never reports 100.
func (p JobProgress) Percent() int {
	if p.Finished() {
		return 100
	}
	if p.Total <= 0 {
		return 0
	}
	pct := p.Done * 100 / p.Total
	return max(0, min(pct, 99))
}

// maxJobFileBytes bounds the progress file: a few counts and a time, far
// under it. A larger file is not one WriteJob wrote.
const maxJobFileBytes = 4 << 10

// ReadJob reads the progress file at path; false when there is none or it
// does not parse (a torn write reads as no job, and the next step rewrites
// it). Only a small regular file is read: a symlink, a device or a file
// larger than maxJobFileBytes reads as no job, so a planted file can never
// make a search read without end.
func ReadJob(path string) (JobProgress, bool) {
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Size() > maxJobFileBytes {
		return JobProgress{}, false
	}
	f, err := os.Open(path) //nolint:gosec // G304: the fixed progress file under the index directory
	if err != nil {
		return JobProgress{}, false
	}
	defer func() { _ = f.Close() }()
	// The file opened is the one checked, not one swapped in since.
	if after, err := f.Stat(); err != nil || !os.SameFile(before, after) {
		return JobProgress{}, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxJobFileBytes+1))
	if err != nil || len(data) > maxJobFileBytes {
		return JobProgress{}, false
	}
	var p JobProgress
	if err := json.Unmarshal(data, &p); err != nil || p.State == "" {
		return JobProgress{}, false
	}
	return p, true
}

// WriteJob replaces the progress file at path atomically: a reader sees the
// previous content or the new, never half of it.
func WriteJob(path string, p JobProgress) error {
	if p.PID == 0 {
		p.PID = os.Getpid()
	}
	if p.Updated.IsZero() {
		p.Updated = time.Now().UTC()
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".embed-job-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(append(data, '\n'))
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(name)
		return errors.Join(werr, cerr)
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// JobStep does one bounded piece of the job, committed before it returns,
// and reports the job's counts after it. A step that returns an error has
// committed nothing more: the next job resumes from what was committed.
type JobStep func(ctx context.Context) (JobProgress, error)

// RunJob runs step until the job is done, recording each step's counts in
// the progress file at path. It is resumable because the work is: a killed
// or cancelled job leaves the file at its last finished step, marked
// running, and the next RunJob's first step takes up from what the steps
// committed. A step that makes no progress over the previous one stops the
// job with an error rather than spinning.
func RunJob(ctx context.Context, path string, step JobStep) (JobProgress, error) {
	var last JobProgress
	first := true
	for {
		if err := ctx.Err(); err != nil {
			return last, err
		}
		p, err := step(ctx)
		if err != nil {
			return last, err
		}
		p.State = JobRunning
		if p.Done >= p.Total {
			p.State = JobDone
		}
		p.PID, p.Updated = 0, time.Time{}
		if err := WriteJob(path, p); err != nil {
			return p, fmt.Errorf("record embedding progress: %w", err)
		}
		if p.Finished() {
			return p, nil
		}
		if !first && p.RunID == last.RunID && p.Done <= last.Done {
			return p, fmt.Errorf("the embedding job made no progress (%d of %d)", p.Done, p.Total)
		}
		last, first = p, false
	}
}
