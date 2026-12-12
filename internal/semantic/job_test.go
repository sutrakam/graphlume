package semantic

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestJobProgressFileRoundTrip: the progress file reads back what was
// written, and a missing file reads as no job.
func TestJobProgressFileRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), JobFile)
	if _, ok := ReadJob(path); ok {
		t.Fatal("a missing progress file read as a job")
	}
	want := JobProgress{RunID: 7, Total: 200, Done: 50, State: JobRunning}
	if err := WriteJob(path, want); err != nil {
		t.Fatal(err)
	}
	got, ok := ReadJob(path)
	if !ok || got.RunID != 7 || got.Total != 200 || got.Done != 50 || got.State != JobRunning {
		t.Fatalf("read back %+v (ok %v), want %+v", got, ok, want)
	}
	if got.Percent() != 25 || got.Finished() {
		t.Errorf("percent %d finished %v, want 25 and not finished", got.Percent(), got.Finished())
	}
	if p := (JobProgress{Total: 3, Done: 3, State: JobRunning}).Percent(); p != 99 {
		t.Errorf("a job not marked done reports %d%%, want 99 at most", p)
	}
	if p := (JobProgress{State: JobDone}).Percent(); p != 100 {
		t.Errorf("a finished job reports %d%%, want 100", p)
	}
}

// TestRunJobResumesFromItsSteps: each step's counts are recorded as it
// finishes, a cancelled job leaves the file saying it is unfinished, and a
// job whose step makes no progress stops instead of spinning.
func TestRunJobResumesFromItsSteps(t *testing.T) {
	path := filepath.Join(t.TempDir(), JobFile)
	done := 0
	ctx, cancel := context.WithCancel(context.Background())
	step := func(ctx context.Context) (JobProgress, error) {
		if done == 2 {
			cancel()
			return JobProgress{}, ctx.Err()
		}
		done++
		return JobProgress{RunID: 1, Total: 4, Done: done}, nil
	}
	if _, err := RunJob(ctx, path, step); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled job returned %v, want context.Canceled", err)
	}
	p, ok := ReadJob(path)
	if !ok || p.Done != 2 || p.State != JobRunning {
		t.Fatalf("after the cancel the file says %+v, want 2 of 4, running", p)
	}

	resume := func(context.Context) (JobProgress, error) {
		done++
		return JobProgress{RunID: 1, Total: 4, Done: done}, nil
	}
	final, err := RunJob(context.Background(), path, resume)
	if err != nil || !final.Finished() || final.Done != 4 {
		t.Fatalf("resumed job: %+v, %v; want 4 of 4, done", final, err)
	}

	stuck := func(context.Context) (JobProgress, error) { return JobProgress{RunID: 1, Total: 4, Done: 1}, nil }
	if _, err := RunJob(context.Background(), path, stuck); err == nil {
		t.Error("a job whose step made no progress did not stop")
	}
}

// TestEmbedJobJSONKeysAreSnakeCase: the progress file is also what
// `semantic embed --json` prints; its keys are snake_case.
func TestEmbedJobJSONKeysAreSnakeCase(t *testing.T) {
	data, err := json.Marshal(JobProgress{RunID: 1, Total: 2, Done: 1, State: JobRunning, PID: 3})
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	for k := range doc {
		if strings.ToLower(k) != k || strings.Contains(k, "-") {
			t.Errorf("key %q is not snake_case", k)
		}
	}
}

// TestReadJobIsBounded: the progress file is read only when it is a small
// regular file; a symlink, or a file larger than any progress file, reads as
// no job rather than being followed or read whole.
func TestReadJobIsBounded(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.json")
	if err := WriteJob(real, JobProgress{RunID: 1, Total: 2, Done: 1, State: JobRunning}); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, JobFile)
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if p, ok := ReadJob(link); ok {
		t.Errorf("a symlinked progress file read as a job: %+v", p)
	}
	big := filepath.Join(dir, "big.json")
	pad := `{"run_id":1,"total":2,"done":1,"state":"running","pad":"` + strings.Repeat("x", maxJobFileBytes) + `"}`
	if err := os.WriteFile(big, []byte(pad), 0o600); err != nil {
		t.Fatal(err)
	}
	if p, ok := ReadJob(big); ok {
		t.Errorf("an oversize progress file read as a job: %+v", p)
	}
}
