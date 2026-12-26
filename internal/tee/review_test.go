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

// What a success printed and is not shown is kept, so that nobody runs a
// build or a migration again to see it.
func TestAShortenedSuccessIsKept(t *testing.T) {
	root := t.TempDir()
	secret := "ghp_" + "aB3dE5fG7hJ9kL1mN3pQ5rS7tU9vW1xY3z"
	r := tryRun(t, root, "echo ran >> runs; seq 1 5000; echo token="+secret+"; seq 5001 9000", func(o *Options) { o.KeepRaw = true })
	if r.ExitCode != 0 || !strings.Contains(r.Shown, "lines omitted") || !strings.HasSuffix(r.Shown, "\n"+ShortenedNote+r.Log) ||
		strings.Contains(r.Shown, "--always-tee") {
		t.Fatalf("%+v", r)
	}
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(r.Log)))
	if err != nil || !strings.Contains(string(b), "\n2500\n") || !strings.HasSuffix(string(b), "\n9000\n") || strings.Contains(string(b), secret) {
		t.Errorf("the log is not the output with its credentials redacted: %v, %d bytes", err, len(b))
	}
	// It is read back by its name, and is not listed among the outputs in
	// which the last failure is looked for.
	if text, err := ReadKept(root, strings.TrimSuffix(filepath.Base(r.Log), ".log")); err != nil || text != string(b) {
		t.Errorf("read back: %v, %d bytes", err, len(text))
	}
	failed := tryRun(t, root, "seq 1 5000; exit 1")
	tryRun(t, root, "seq 1 5000")
	if kept, err := ListKept(root); err != nil || len(kept) != 1 || kept[0].ID+".log" != filepath.Base(failed.Log) {
		t.Errorf("%v %+v", err, kept)
	}
	// An unredacted copy is still only of a failure, or of a log asked for.
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(RawDir))); err == nil || r.RawLog != "" {
		t.Error("a raw copy was kept of a command that succeeded")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "runs")); string(b) != "ran\n" {
		t.Errorf("%q", b)
	}
	// Shown whole, it leaves nothing, and neither does a line that only looks
	// like a gap.
	for _, c := range []string{"seq 1 5", "echo '[... 3 lines omitted ...]'"} {
		root := t.TempDir()
		if r := tryRun(t, root, c); r.Log != "" || strings.Contains(r.Shown, "graphlume") {
			t.Errorf("%s: %+v", c, r)
		}
		if _, err := os.Stat(filepath.Join(root, ".graphlume")); err == nil {
			t.Errorf("%s: a directory was created", c)
		}
	}
}

// Where nothing can be kept, a success is not cut either, and says why.
func TestASuccessOutsideAProjectIsShownWhole(t *testing.T) {
	r := tryRun(t, "", "seq 1 5000", func(o *Options) { o.Cwd = t.TempDir() })
	if r.ExitCode != 0 || r.Log != "" || strings.Contains(r.Shown, "omitted") || !strings.Contains(r.Shown, "\n2500\n") ||
		!strings.HasSuffix(r.Shown, UnsavedNote+"not in a project") {
		t.Errorf("%.200s ... %s", r.Shown, r.Shown[max(0, len(r.Shown)-200):])
	}
}

func TestLogsAreBoundedInBytes(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, filepath.FromSlash(Dir))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i, size := range []int64{MaxBytes + 1, MaxBytes / 2, 10} { // the latest first; sparse files
		p := filepath.Join(dir, "20260101-000000-0000000"+string(rune('0'+i))+".log")
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(p, size); err != nil {
			t.Skip("no sparse files")
		}
		if err := os.Chtimes(p, now, now.Add(-time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	s := openDir(root)
	defer s.close()
	s.prune(now)
	if got := logs(t, root); len(got) != 1 || !strings.HasSuffix(got[0], "00.log") {
		t.Errorf("left: %v", got)
	}
}

// More than is read back at once still shows the failure in its middle.
func TestAVeryLongOutputShowsTheFailureInItsMiddle(t *testing.T) {
	root := t.TempDir()
	r := tryRun(t, root, "seq 1000000 1400000; echo 'ValueError: the cause'; seq 2000000 2400000")
	if r.RawBytes <= readLimit || !strings.Contains(r.Shown, "ValueError: the cause") || r.Log == "" {
		t.Errorf("%d bytes: %s", r.RawBytes, r.Shown)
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
