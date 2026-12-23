package tee

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A success shortened past recall says how to see all of it.
func TestAShortenedSuccessNamesTheWayToAllOfIt(t *testing.T) {
	r := tryRun(t, t.TempDir(), "seq 1 5000")
	if r.ExitCode != 0 || r.Log != "" || !strings.Contains(r.Shown, "lines omitted") || !strings.Contains(r.Shown, "--always-tee") {
		t.Errorf("%+v", r)
	}
	if r := tryRun(t, t.TempDir(), "seq 1 5"); strings.Contains(r.Shown, "always-tee") {
		t.Errorf("%+v", r)
	}
}

// A process the command leaves running goes on running.
func TestALeftoverProcessSurvives(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no background jobs")
	}
	root := t.TempDir()
	r := tryRun(t, root, `(i=0; while [ $i -lt 8 ]; do sleep 1; echo tick; echo x >> ticks; i=$((i+1)); done) & echo started`)
	if r.ExitCode != 0 || !strings.Contains(r.Shown, "started") {
		t.Fatalf("%+v", r)
	}
	// Ticks are a second apart on an idle machine; the window is wide so a
	// loaded one still sees five.
	var b []byte
	for range 120 {
		time.Sleep(500 * time.Millisecond)
		if b, _ = os.ReadFile(filepath.Join(root, "ticks")); strings.Count(string(b), "x") >= 5 {
			return
		}
	}
	t.Errorf("stopped after %d ticks: it was killed by its output going away", strings.Count(string(b), "x"))
}

// Killed outright, the wrapper cannot report; what was printed is still there.
func TestAKilledWrapperLeavesTheOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no signals")
	}
	if dir := os.Getenv("GRAPHLUME_TEE_TEST_CHILD"); dir != "" {
		tryRun(t, dir, "echo before the kill; echo x > started; sleep 20")
		return
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(Dir)), 0o700); err != nil {
		t.Fatal(err)
	}
	c := exec.Command(os.Args[0], "-test.run", "^TestAKilledWrapperLeavesTheOutput$")
	c.Env = append(os.Environ(), "GRAPHLUME_TEE_TEST_CHILD="+root)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	started := false
	for range 1200 {
		if _, err := os.Stat(filepath.Join(root, "started")); err == nil {
			started = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = c.Process.Kill()
	_ = c.Wait()
	if !started {
		t.Fatal("the child test never reached its command in 60 s")
	}
	files := logs(t, root)
	if len(files) != 1 {
		t.Fatalf("%v", files)
	}
	if b, _ := os.ReadFile(files[0]); string(b) != "before the kill\n" {
		t.Errorf("%q", b)
	}
}

func TestLogsArePrunedByASuccessToo(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, filepath.FromSlash(Dir))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, "20260101-000000-00000000.log")
	if err := os.WriteFile(old, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	long := time.Now().Add(-MaxAge - time.Hour)
	if err := os.Chtimes(old, long, long); err != nil {
		t.Fatal(err)
	}
	tryRun(t, root, "echo ok")
	if _, err := os.Stat(old); err == nil {
		t.Error("an expired log outlived a run that succeeded")
	}
}

func TestOneEndlessLineIsCountedInBytes(t *testing.T) {
	root := t.TempDir()
	r := tryRun(t, root, "head -c 5000000 /dev/zero | tr '\\0' 'a '; exit 1")
	if r.ExitCode != 1 || strings.Contains(r.Shown, "[... 0 lines omitted") {
		t.Errorf("%.300s", r.Shown)
	}
	if fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(r.Log))); err != nil || fi.Size() != 5000000 {
		t.Errorf("%v %v", fi, err)
	}
}
