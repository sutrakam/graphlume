package enrich

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestStateRoundTripsAndIsPrivate(t *testing.T) {
	dir := t.TempDir()
	s := State{PID: 42, Phase: PhaseRunning, BaseRun: 7, Steps: []Step{
		{Project: "a", Indexer: "scip-python", Status: "done"},
		{Project: "b", Indexer: "scip-typescript", Status: "running"},
	}}
	if err := Save(dir, s); err != nil {
		t.Fatal(err)
	}
	got, ok := Load(dir)
	if !ok || got.PID != 42 || got.BaseRun != 7 || len(got.Steps) != 2 {
		t.Fatalf("loaded %+v, %v", got, ok)
	}
	if done, total := got.Done(); done != 1 || total != 2 {
		t.Errorf("done %d of %d, want 1 of 2", done, total)
	}
	if p := got.Pending(); len(p) != 1 || p[0] != "b" {
		t.Errorf("pending %v", p)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(statePath(dir))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("state mode %v, want 0600", fi.Mode().Perm())
		}
	}
}

// TestConcurrentReadersNeverSeeHalfAState: Save renames a complete file over
// the old one, so a reader racing it gets one state or the other.
func TestConcurrentReadersNeverSeeHalfAState(t *testing.T) {
	dir := t.TempDir()
	big := State{Phase: PhaseRunning}
	for i := 0; i < 200; i++ {
		big.Steps = append(big.Steps, Step{Project: filepath.Join("svc", string(rune('a'+i%26))), Indexer: "scip-python", Status: "queued"})
	}
	if err := Save(dir, big); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			big.Heartbeat = int64(i)
			_ = Save(dir, big)
		}
	}()
	for i := 0; i < 500; i++ {
		s, ok := Load(dir)
		if !ok || len(s.Steps) != 200 {
			close(stop)
			wg.Wait()
			t.Fatalf("read %d: ok=%v steps=%d", i, ok, len(s.Steps))
		}
	}
	close(stop)
	wg.Wait()
}

// TestASymlinkedStateIsNotTrusted: a repository can ship .graphlume/; a state
// file that is a symbolic link is ignored, and the directory is not written
// through one.
func TestASymlinkedStateIsNotTrusted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	dir := t.TempDir()
	elsewhere := t.TempDir()
	if err := Save(elsewhere, State{PID: 1, Phase: PhaseRunning}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(statePath(elsewhere), statePath(dir)); err != nil {
		t.Fatal(err)
	}
	if _, ok := Load(dir); ok {
		t.Error("a symlinked state file was trusted")
	}
	linked := t.TempDir()
	if err := os.Symlink(elsewhere, Dir(linked)); err != nil {
		t.Fatal(err)
	}
	if err := Save(linked, State{Phase: PhaseDone}); err == nil {
		t.Error("state was written through a symlinked enrich directory")
	}
}

func TestACorruptStateIsNoState(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath(dir), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := Load(dir); ok {
		t.Error("a corrupt state loaded")
	}
}

// TestAForgedPidIsNotOwned: a pid planted in a cloned repository's state may
// name any process; only a GraphLume enricher is ever signalled.
func TestAForgedPidIsNotOwned(t *testing.T) {
	if Owned(os.Getpid()) {
		t.Error("this process (not an enricher) counted as owned")
	}
	if Owned(1) {
		t.Error("pid 1 counted as owned")
	}
	if Owned(0) || Owned(-5) {
		t.Error("non-positive pids counted as owned")
	}
}

func TestInterruptedWhenTheProcessIsGone(t *testing.T) {
	s := State{PID: 999999, Phase: PhaseRunning}
	if !s.Interrupted() || s.Running() {
		t.Errorf("a dead pid with a running state: interrupted=%v running=%v", s.Interrupted(), s.Running())
	}
	s.Phase = PhaseDone
	if s.Interrupted() {
		t.Error("a finished state counted as interrupted")
	}
}

// Failed is what `enrich status` names as the indexers that did not finish;
// a step still running or reused is not one of them.
func TestFailedListsOnlyTheStepsThatFailed(t *testing.T) {
	s := State{Steps: []Step{
		{Project: "a", Status: "done"}, {Project: "b", Status: "failed"},
		{Project: "c", Status: "running"}, {Project: "d", Status: "failed"}, {Project: "e", Status: "reused"},
	}}
	got := s.Failed()
	if len(got) != 2 || got[0].Project != "b" || got[1].Project != "d" {
		t.Errorf("Failed() = %+v; want b and d", got)
	}
	if (State{}).Failed() != nil {
		t.Error("a state with no steps has failed steps")
	}
}

// The enrich directory can arrive in a repository; Save never writes through
// one that is a file or a symbolic link.
func TestSaveRefusesAnEnrichPathThatIsNotADirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(Dir(dir), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Save(dir, State{PID: 1}); err == nil || !strings.Contains(err.Error(), "is not a directory") {
		t.Errorf("Save over a file = %v; want a refusal", err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	link, elsewhere := t.TempDir(), t.TempDir()
	if err := os.Symlink(elsewhere, Dir(link)); err != nil {
		t.Fatal(err)
	}
	if err := Save(link, State{PID: 1}); err == nil {
		t.Error("Save wrote through a symbolic link")
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Errorf("the link's target was written: %v", entries)
	}
}
