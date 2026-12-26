package tee

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func sh(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no POSIX shell")
	}
	return p
}

func tryRun(t *testing.T, root, command string, change ...func(*Options)) Result {
	t.Helper()
	o := Options{Root: root, Cwd: root, Shell: sh(t), Command: command, Args: strings.Fields(command), MaxTokens: 200}
	for _, f := range change {
		f(&o)
	}
	r, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func logs(t *testing.T, root string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(Dir), "*"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSuccessKeepsNothing(t *testing.T) {
	root := t.TempDir()
	r := tryRun(t, root, "echo '--- PASS: TestA (0.00s)'; echo PASS")
	if r.ExitCode != 0 || r.Log != "" || r.Shown != "PASS\n[not shown: 1 passing tests]" || r.RawBytes == 0 {
		t.Errorf("%+v", r)
	}
	if _, err := os.Stat(filepath.Join(root, ".graphlume")); err == nil {
		t.Error("a directory was created for a command that succeeded")
	}
}

func TestFailureKeepsEveryByteAndTheExitCode(t *testing.T) {
	root := t.TempDir()
	// Escapes, NUL, invalid UTF-8, carriage returns and a missing last newline.
	want := "\x1b[31mred\x1b[0m\rover\n\x00\xff\xfe\n--- PASS: TestA\nlast"
	raw := filepath.Join(root, "raw")
	if err := os.WriteFile(raw, []byte(want), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, code := range []int{1, 2, 3, 42, 126, 127, 255} {
		r := tryRun(t, root, fmt.Sprintf("cat raw; exit %d", code))
		if r.ExitCode != code || r.RawBytes != int64(len(want)) {
			t.Errorf("exit %d: %+v", code, r)
		}
		if !regexp.MustCompile(`^\.graphlume/tee/\d{8}-\d{6}-[0-9a-f]{8}\.log$`).MatchString(r.Log) ||
			!strings.HasSuffix(r.Shown, "\n[graphlume tee] full output saved, credentials redacted: "+r.Log) {
			t.Errorf("exit %d: %q", code, r.Shown)
		}
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(r.Log)))
		if err != nil || string(got) != want {
			t.Errorf("the log is not what the command printed: %v %q", err, got)
		}
		fi, _ := os.Stat(filepath.Join(root, filepath.FromSlash(r.Log)))
		if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
			t.Errorf("mode %v", fi.Mode())
		}
		if strings.ContainsAny(r.Shown, "\x1b\r") || strings.Contains(r.Shown, "PASS") {
			t.Errorf("%q", r.Shown)
		}
	}
	if b, err := os.ReadFile(filepath.Join(root, ".graphlume", ".gitignore")); err != nil || string(b) != "*\n" {
		t.Errorf(".gitignore: %v %q", err, b)
	}
}

func TestStandardErrorIsKeptInOrder(t *testing.T) {
	root := t.TempDir()
	r := tryRun(t, root, "echo one; echo two >&2; echo three; exit 1")
	if b, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(r.Log))); string(b) != "one\ntwo\nthree\n" {
		t.Errorf("%q", b)
	}
}

func TestAlwaysTeeAndSilentFailure(t *testing.T) {
	root := t.TempDir()
	if r := tryRun(t, root, "echo fine", func(o *Options) { o.AlwaysTee = true }); r.ExitCode != 0 || r.Log == "" || !strings.Contains(r.Shown, "full output saved") {
		t.Errorf("%+v", r)
	}
	if r := tryRun(t, root, "exit 9"); r.ExitCode != 9 || r.Shown != "" || r.Log != "" {
		t.Errorf("a command that printed nothing: %+v", r)
	}
}

func TestSignalsAndMissingPrograms(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no signals")
	}
	root := t.TempDir()
	if r := tryRun(t, root, "echo x; kill -TERM $$"); r.ExitCode != 143 {
		t.Errorf("ended by SIGTERM: %d", r.ExitCode)
	}
	if r := tryRun(t, root, "no-such-program-here --x"); r.ExitCode != 127 || !strings.Contains(r.Shown, "no-such-program-here") {
		t.Errorf("%+v", r)
	}
	if _, err := Run(context.Background(), Options{Root: root, Shell: filepath.Join(root, "nosh"), Command: "x"}); err == nil {
		t.Error("a missing shell was not an error")
	}
}

// Stopped from outside, as Claude Code does at a tool's timeout: what was
// printed is still shown and kept.
func TestCancelledCommandStillReports(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no signals")
	}
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for range 500 {
			time.Sleep(10 * time.Millisecond)
			if _, err := os.Stat(filepath.Join(root, "started")); err == nil {
				break
			}
		}
		cancel()
	}()
	start := time.Now()
	r, err := Run(ctx, Options{Root: root, Cwd: root, Shell: sh(t), MaxTokens: 200,
		Command: "echo begun; echo x > started; exec sleep 60"})
	if err != nil || r.ExitCode != 143 || !strings.Contains(r.Shown, "begun") || r.Log == "" {
		t.Errorf("%v %+v", err, r)
	}
	if d := time.Since(start); d > 30*time.Second {
		t.Errorf("took %s", d)
	}
}

// A server the command leaves running holds its output open for ever.
func TestALeftoverProcessDoesNotHoldTheResult(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no background jobs")
	}
	start := time.Now()
	r := tryRun(t, t.TempDir(), "sleep 40 & echo done")
	if r.ExitCode != 0 || r.Shown != "done" || time.Since(start) > 25*time.Second {
		t.Errorf("%+v after %s", r, time.Since(start))
	}
}

func TestStandardInputIsPassedOn(t *testing.T) {
	r := tryRun(t, t.TempDir(), "cat", func(o *Options) { o.Stdin = strings.NewReader("hello") })
	if r.Shown != "hello" {
		t.Errorf("%+v", r)
	}
}

// More output than is held in memory goes to a file, whole.
func TestLargeFailureIsKeptWhole(t *testing.T) {
	root := t.TempDir()
	const lines = 120000
	r := tryRun(t, root, fmt.Sprintf(`i=0; while [ $i -lt %d ]; do echo "row $i of a long output, padded to be longer"; i=$((i+1)); done; echo "FAIL: the end"; exit 4`, lines))
	if r.ExitCode != 4 || r.RawBytes <= readLimit || len(r.Shown) > 1200 {
		t.Fatalf("exit %d, %d raw, %d shown", r.ExitCode, r.RawBytes, len(r.Shown))
	}
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(r.Log)))
	if err != nil || int64(len(b)) != r.RawBytes || strings.Count(string(b), "\n") != lines+1 {
		t.Errorf("%d bytes, %d lines, %v", len(b), strings.Count(string(b), "\n"), err)
	}
	if !strings.Contains(r.Shown, "row 0 of") || !strings.Contains(r.Shown, "FAIL: the end") {
		t.Errorf("%s", r.Shown)
	}
	if got := logs(t, root); len(got) != 1 {
		t.Errorf("files left: %v", got)
	}
}

// A long success leaves its log and nothing else.
func TestLargeSuccessLeavesOnlyItsLog(t *testing.T) {
	root := t.TempDir()
	r := tryRun(t, root, "head -c 6000000 /dev/zero | tr '\\0' 'x' | fold -w 100")
	if r.ExitCode != 0 || r.RawBytes < 6000000 {
		t.Skipf("no such tools here: %+v", r.ExitCode)
	}
	if got := logs(t, root); len(got) != 1 || r.Log == "" || filepath.Base(got[0]) != filepath.Base(r.Log) {
		t.Errorf("files left: %v, log %q", got, r.Log)
	}
}

// When nothing can be kept, nothing is left out.
func TestUnsavableOutputIsShownWhole(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".graphlume"), []byte("a file"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := tryRun(t, root, `i=0; while [ $i -lt 400 ]; do echo "line $i of output"; i=$((i+1)); done; exit 5`)
	if r.ExitCode != 5 || r.Log != "" || !strings.Contains(r.Shown, "line 200 of output") || !strings.Contains(r.Shown, "could not be saved") {
		t.Errorf("exit %d, %d bytes", r.ExitCode, len(r.Shown))
	}
	r = tryRun(t, "", "echo x; exit 6", func(o *Options) { o.Cwd = t.TempDir() })
	if r.ExitCode != 6 || !strings.Contains(r.Shown, "not in a project") {
		t.Errorf("%+v", r)
	}
}

// A checkout can hold a link where the log directory goes.
func TestLogsAreNotWrittenThroughLinks(t *testing.T) {
	for _, link := range []string{".graphlume", ".graphlume/tee"} {
		root, outside := t.TempDir(), t.TempDir()
		if filepath.Dir(link) != "." {
			if err := os.MkdirAll(filepath.Join(root, filepath.Dir(link)), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(outside, filepath.Join(root, filepath.FromSlash(link))); err != nil {
			t.Skip("no symbolic links")
		}
		r := tryRun(t, root, "echo x; exit 1")
		if e, _ := os.ReadDir(outside); len(e) != 0 || r.Log != "" || r.ExitCode != 1 {
			t.Errorf("%s: %d files outside, %+v", link, len(e), r)
		}
	}
}

func TestPrune(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, filepath.FromSlash(Dir))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	put := func(name string, age time.Duration) {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 60 {
		put(fmt.Sprintf("20260101-000000-%08x.log", i), time.Duration(i+1)*time.Minute)
	}
	put("20260101-000000-aaaaaaaa.log", MaxAge+time.Hour)
	put("1-abc.partial", 25*time.Hour)
	put("2-abc.partial", time.Hour)
	put("notes.txt", 1000*time.Hour)
	put("my.log", 1000*time.Hour)
	s := openDir(root)
	s.prune(now)
	s.close()
	left := map[string]bool{}
	for _, p := range logs(t, root) {
		left[filepath.Base(p)] = true
	}
	if len(left) != MaxLogs+3 || !left["20260101-000000-00000000.log"] || left[fmt.Sprintf("20260101-000000-%08x.log", MaxLogs)] ||
		left["20260101-000000-aaaaaaaa.log"] || left["1-abc.partial"] || !left["2-abc.partial"] || !left["notes.txt"] || !left["my.log"] {
		t.Errorf("%d left: %v", len(left), left)
	}
	// By age alone, under the count.
	s = openDir(root)
	s.prune(now.Add(MaxAge - 30*time.Minute))
	s.close()
	n := 0
	for _, p := range logs(t, root) {
		if logName.MatchString(filepath.Base(p)) {
			n++
		}
	}
	if n != 30 {
		t.Errorf("%d logs, want the 30 no older than %s", n, MaxAge)
	}
}

func TestARunPrunes(t *testing.T) {
	root := t.TempDir()
	for range MaxLogs + 5 {
		tryRun(t, root, "echo x; exit 1")
	}
	if got := logs(t, root); len(got) != MaxLogs {
		t.Errorf("%d logs", len(got))
	}
}

func TestConcurrentRunsKeepTheirOwnLogs(t *testing.T) {
	root := t.TempDir()
	fixed := time.Now()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := Run(context.Background(), Options{Root: root, Cwd: root, Shell: sh(t), MaxTokens: 200,
				Command: fmt.Sprintf("echo run %d; exit 1", i), Now: func() time.Time { return fixed }})
			if err != nil {
				t.Error(err)
				return
			}
			b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(r.Log)))
			if err != nil || string(b) != fmt.Sprintf("run %d\n", i) {
				t.Errorf("run %d: %v %q", i, err, b)
			}
		}()
	}
	wg.Wait()
}

func TestNoShellRunsTheArgsDirectly(t *testing.T) {
	root := t.TempDir()
	r, err := Run(context.Background(), Options{Root: root, Cwd: root, Command: "go version", Args: []string{"go", "version"}, MaxTokens: 200})
	if err != nil || r.ExitCode != 0 || !strings.Contains(r.Shown, "go version") {
		t.Fatalf("%v %+v", err, r)
	}
	if strings.Count(r.Shown, NoShellNote) != 1 {
		t.Errorf("note not shown once: %q", r.Shown)
	}
	if _, err := Run(context.Background(), Options{Root: root, Cwd: root, Command: "x"}); err == nil {
		t.Error("no shell and no words ran")
	}
}

// Output cut to its budget carries exactly one line saying it was
// shortened and how to get the rest; output shown whole carries none.
func TestShortenedOutputSaysSoOnce(t *testing.T) {
	root := t.TempDir()
	for _, c := range []struct {
		name, command string
		alwaysTee     bool
		cut           bool
		rest          string
	}{
		{"passed, cut", "seq 1 5000", false, true, ".graphlume/tee/"},
		{"failed, cut", "seq 1 5000; exit 1", false, true, ".graphlume/tee/"},
		{"kept, cut", "seq 1 5000", true, true, ".graphlume/tee/"},
		{"failed, whole", "echo one; exit 1", false, false, ""},
		{"passed, whole", "echo one", false, false, ""},
	} {
		r := tryRun(t, root, c.command, func(o *Options) { o.AlwaysTee = c.alwaysTee })
		var notices []string
		for _, line := range strings.Split(r.Shown, "\n") {
			if strings.Contains(line, "shortened") {
				notices = append(notices, line)
			}
		}
		if !c.cut {
			if len(notices) != 0 {
				t.Errorf("%s: shown whole, yet %q", c.name, notices)
			}
			continue
		}
		if !strings.Contains(r.Shown, " omitted ...]") {
			t.Fatalf("%s: not cut: %q", c.name, r.Shown)
		}
		if len(notices) != 1 || !strings.Contains(notices[0], c.rest) {
			t.Errorf("%s: %d notices %q, want one naming %q:\n%s", c.name, len(notices), notices, c.rest, r.Shown)
		}
	}
}
