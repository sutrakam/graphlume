package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/enrich"
)

// liveProcess starts a process that stands in for an enricher: alive until
// the returned function ends it.
func liveProcess(t *testing.T) (pid int, end func()) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a sleep process")
	}
	c := exec.Command("sleep", "60")
	if err := c.Start(); err != nil {
		t.Skip("cannot start sleep:", err)
	}
	ended := false
	end = func() {
		if !ended {
			ended = true
			_ = c.Process.Kill()
			_ = c.Wait()
		}
	}
	t.Cleanup(end)
	return c.Process.Pid, end
}

// runWait runs `enrich wait` and returns its output and error, failing the
// test when it has not returned within limit.
func runWait(t *testing.T, g *Global, limit time.Duration, during func()) (string, error) {
	t.Helper()
	cmd := newEnrichWaitCmd(g)
	var out bytes.Buffer
	cmd.SetOut(&out)
	ctx, cancel := context.WithTimeout(context.Background(), limit+5*time.Second)
	defer cancel()
	cmd.SetContext(ctx)
	done := make(chan error, 1)
	go func() { done <- cmd.RunE(cmd, nil) }()
	during()
	select {
	case err := <-done:
		if ctx.Err() != nil {
			t.Fatalf("enrich wait was still waiting after %s (another enrichment replaced the one it waited for); output:\n%s", limit+5*time.Second, out.String())
		}
		return out.String(), err
	case <-time.After(limit + 6*time.Second):
		t.Fatal("enrich wait did not return")
		return "", nil
	}
}

// Under the torture run `enrich wait` ran past 600 s: each time the enricher
// it waited for ended, a new one had replaced it, and the state file always
// read "running". It now waits for the enrichment running when it started,
// reports how that one ended and that a newer one runs, and exits by that
// outcome.
func TestEnrichWaitEndsWithTheEnrichmentItWaitedFor(t *testing.T) {
	dir := t.TempDir()
	seedIndex(t, dir)
	g := testGlobal(t, dir)
	idx := filepath.Join(dir, IndexDir)
	first, end := liveProcess(t)
	if err := enrich.Save(idx, enrich.State{PID: first, Started: 1000, Phase: enrich.PhaseRunning}); err != nil {
		t.Fatal(err)
	}
	out, err := runWait(t, g, 3*time.Second, func() {
		time.Sleep(300 * time.Millisecond)
		// The first ends done and a second starts at once, recording it.
		if err := enrich.Save(idx, enrich.State{PID: os.Getpid(), Started: 2000, Phase: enrich.PhaseRunning,
			Previous: &enrich.Previous{PID: first, Started: 1000, Finished: 1500, Phase: enrich.PhaseDone}}); err != nil {
			t.Error(err)
		}
		end()
	})
	if err != nil {
		t.Fatalf("err = %v, want exit 0 for a finished enrichment\n%s", err, out)
	}
	for _, want := range []string{fmt.Sprintf("pid %d", first), "finished", fmt.Sprintf("pid %d", os.Getpid()), "still running"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

// The enrichment waited for failed before it was replaced: exit 1.
func TestEnrichWaitReportsAReplacedFailure(t *testing.T) {
	dir := t.TempDir()
	seedIndex(t, dir)
	g := testGlobal(t, dir)
	idx := filepath.Join(dir, IndexDir)
	first, end := liveProcess(t)
	if err := enrich.Save(idx, enrich.State{PID: first, Started: 1000, Phase: enrich.PhaseRunning}); err != nil {
		t.Fatal(err)
	}
	out, err := runWait(t, g, 3*time.Second, func() {
		time.Sleep(300 * time.Millisecond)
		if err := enrich.Save(idx, enrich.State{PID: os.Getpid(), Started: 2000, Phase: enrich.PhaseRunning,
			Previous: &enrich.Previous{PID: first, Started: 1000, Finished: 1500, Phase: enrich.PhaseFailed, Error: "boom"}}); err != nil {
			t.Error(err)
		}
		end()
	})
	var ec *ExitCodeError
	if !errors.As(err, &ec) || ec.Code != 1 {
		t.Fatalf("err = %v, want exit 1\n%s", err, out)
	}
	if !strings.Contains(out, "failed: boom") {
		t.Errorf("output lacks the failure:\n%s", out)
	}
}

// Replaced, and how it ended was not recorded (two replacements between
// two looks, or an enricher from an older build): exit 3, naming the
// enrichment that runs now.
func TestEnrichWaitReplacedWithoutARecordedEnd(t *testing.T) {
	dir := t.TempDir()
	seedIndex(t, dir)
	g := testGlobal(t, dir)
	idx := filepath.Join(dir, IndexDir)
	first, end := liveProcess(t)
	if err := enrich.Save(idx, enrich.State{PID: first, Started: 1000, Phase: enrich.PhaseRunning}); err != nil {
		t.Fatal(err)
	}
	out, err := runWait(t, g, 3*time.Second, func() {
		time.Sleep(300 * time.Millisecond)
		if err := enrich.Save(idx, enrich.State{PID: os.Getpid(), Started: 2000, Phase: enrich.PhaseRunning}); err != nil {
			t.Error(err)
		}
		end()
	})
	var ec *ExitCodeError
	if !errors.As(err, &ec) || ec.Code != 3 {
		t.Fatalf("err = %v, want exit 3\n%s", err, out)
	}
	if !strings.Contains(out, fmt.Sprintf("replaced by pid %d, which is still running", os.Getpid())) {
		t.Errorf("output does not name the replacement:\n%s", out)
	}
}

// An enricher records how the one before it ended, so a wait on that one
// can still report it after the state file moved on.
func TestEnrichRecordsTheEnrichmentItReplaced(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	seedIndex(t, dir)
	g := testGlobal(t, dir)
	idx := filepath.Join(dir, IndexDir)
	if err := enrich.Save(idx, enrich.State{PID: 999999, Started: 1000, Finished: 1200, Phase: enrich.PhaseFailed, Error: "boom"}); err != nil {
		t.Fatal(err)
	}
	if err := runEnrich(context.Background(), g, &bytes.Buffer{}, enrichOptions{}); err != nil {
		t.Fatal(err)
	}
	s, ok := enrich.Load(idx)
	if !ok || s.Previous == nil {
		t.Fatalf("state %+v, want the replaced enrichment recorded", s)
	}
	if p := *s.Previous; p.PID != 999999 || p.Started != 1000 || p.Phase != enrich.PhaseFailed || p.Error != "boom" {
		t.Errorf("previous = %+v", p)
	}
}

// `graphlume --json enrich` printed nothing at all. It prints one JSON
// document: the phase, and each indexer and how it ended, as `enrich status
// --json` does.
func TestEnrichUnderJSONPrintsOneDocument(t *testing.T) {
	dir := t.TempDir()
	seedIndex(t, dir)
	g := testGlobal(t, dir)
	g.JSON = true
	cmd := newEnrichCmd(g)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetContext(context.Background())
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Present bool         `json:"present"`
		Running bool         `json:"running"`
		Summary string       `json:"summary"`
		State   enrich.State `json:"state"`
	}
	dec := json.NewDecoder(bytes.NewReader(out.Bytes()))
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("--json enrich printed no JSON document: %v\n%q", err, out.String())
	}
	if dec.More() {
		t.Errorf("more than one document:\n%s", out.String())
	}
	if !doc.Present || doc.Running || doc.State.Phase != enrich.PhaseDone || doc.State.PID != os.Getpid() || doc.Summary == "" {
		t.Errorf("document = %+v, want this finished run", doc)
	}
}

// Under --json, an enricher that finds another running says so as JSON.
func TestEnrichAlreadyRunningUnderJSON(t *testing.T) {
	dir := t.TempDir()
	seedIndex(t, dir)
	g := testGlobal(t, dir)
	g.JSON = true
	idx := filepath.Join(dir, IndexDir)
	if err := os.MkdirAll(enrich.Dir(idx), 0o700); err != nil {
		t.Fatal(err)
	}
	held, err := fs.TryLock(filepath.Join(enrich.Dir(idx), enrichLockName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Unlock() }()
	if err := enrich.Save(idx, enrich.State{PID: os.Getpid(), Started: 1000, Phase: enrich.PhaseRunning}); err != nil {
		t.Fatal(err)
	}
	cmd := newEnrichCmd(g)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetContext(context.Background())
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("not one JSON document: %v\n%q", err, out.String())
	}
	if doc["already_running"] != true || doc["running"] != true {
		t.Errorf("document = %v, want already_running and running", doc)
	}
}

// An enrichment that writes how it ended and exits between the wait's read of
// the state and its look at the process was reported as interrupted.
func TestEnrichWaitDoesNotMistakeAnEndForAnInterruption(t *testing.T) {
	dir := t.TempDir()
	seedIndex(t, dir)
	g := testGlobal(t, dir)
	idx := filepath.Join(dir, IndexDir)
	poll := enrichWaitPoll
	enrichWaitPoll = 50 * time.Microsecond
	defer func() { enrichWaitPoll = poll }()
	for i := range 60 {
		pid, end := liveProcess(t)
		s := enrich.State{PID: pid, Started: 1000, Phase: enrich.PhaseRunning}
		if err := enrich.Save(idx, s); err != nil {
			t.Fatal(err)
		}
		out, err := runWait(t, g, 10*time.Second, func() {
			time.Sleep(5 * time.Millisecond)
			s.Phase, s.Finished = enrich.PhaseDone, 1500
			if err := enrich.Save(idx, s); err != nil {
				t.Error(err)
			}
			end()
		})
		if err != nil {
			t.Fatalf("round %d: err = %v, want exit 0 for a finished enrichment\n%s", i, err, out)
		}
	}
}
