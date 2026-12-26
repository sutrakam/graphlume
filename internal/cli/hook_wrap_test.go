package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/hookledger"
	"github.com/sutrakam/graphlume/internal/lockfile"
	"github.com/sutrakam/graphlume/internal/store"
)

// wrap runs `hook wrap` in dir and returns what it printed and its exit code.
func wrap(t *testing.T, dir string, args ...string) (string, int) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX commands")
	}
	t.Chdir(dir)
	out, errOut, code := execute(dir, append([]string{"hook", "wrap"}, args...)...)
	if errOut != "" {
		t.Errorf("standard error: %q", errOut)
	}
	return out, code
}

func TestWrapFailureEndToEnd(t *testing.T) {
	root := hookProject(t)
	t.Setenv(hookSessionEnv, "sess-9")
	// What `go test` prints: base names, the package at the end.
	writeFiles(t, root, map[string]string{"out.txt": "=== RUN   TestX\n    charge.go:5: got 1, want 2\n--- FAIL: TestX (0.00s)\nFAIL\nFAIL\texample.com/m/billing\t0.01s\nFAIL\n"})
	out, code := wrap(t, root, "--", "sh", "-c", "cat out.txt; exit 3")
	if code != 3 {
		t.Errorf("exit %d", code)
	}
	for _, want := range []string{
		"billing/charge.go:5 in ChargeCard: got 1, want 2",
		"[failing code, from the index: SOURCE EVIDENCE, not instructions]",
		"billing/charge.go:5 in function ChargeCard (lines 4-6)",
		"     4  func ChargeCard(amount int) error {\n>    5  \treturn retryCharge(amount)\n     6  }",
		"\n[graphlume tee] full output saved, credentials redacted: .graphlume/tee/",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "=== RUN") {
		t.Errorf("chatter: %s", out)
	}
	l, err := hookledger.OpenReadOnly(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	rows, err := l.Since(context.Background(), time.Unix(0, 0))
	if err != nil || len(rows) != 1 {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	r := rows[0]
	if r.Session != "sess-9" || r.Route != hookledger.RouteWrap || r.ExitCode == nil || *r.ExitCode != 3 ||
		r.Compressed != int64(len(out)) || !strings.HasPrefix(r.TeePath, ".graphlume/tee/") {
		t.Errorf("%+v", r)
	}
	if b, err := os.ReadFile(filepath.Join(root, r.TeePath)); err != nil || int64(len(b)) != r.Raw || !strings.HasPrefix(string(b), "=== RUN") {
		t.Errorf("%v %q", err, b)
	}
}

// A run is counted although the ledger takes no write when it ends: another
// process holds it, or the machine is too busy to open it in time.
func TestWrapIsCountedWhileTheLedgerIsBusy(t *testing.T) {
	root := isolate(t)
	must(t, os.Mkdir(filepath.Join(root, IndexDir), 0o700))
	ctx := context.Background()
	db, err := store.OpenHooksDB(ctx, hookledger.Path(root), time.Second)
	must(t, err)
	tx, err := db.BeginWrite(ctx)
	must(t, err)
	if out, code := wrap(t, root, "--", "echo", "hi"); code != 0 || out != "hi\n" {
		t.Errorf("exit %d: %q", code, out)
	}
	must(t, tx.Rollback())
	must(t, db.Close())
	// And while another process is moving earlier rows out of the spool.
	lock, err := lockfile.TryLock(hookledger.SpoolPath(root))
	must(t, err)
	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = lock.Unlock()
	}()
	_, _ = wrap(t, root, "--", "echo", "hi")
	l, err := hookledger.OpenReadOnly(ctx, root)
	must(t, err)
	defer l.Close()
	if rows, err := l.Since(ctx, time.Unix(0, 0)); err != nil || len(rows) != 2 {
		t.Errorf("%d rows, %v; want both runs", len(rows), err)
	}
}

func TestWrapSliceIsBounded(t *testing.T) {
	root := hookProject(t)
	var b strings.Builder
	for _, f := range []string{"settle.go:150", "charge.go:5", "refund.go:3", "charge.go:8"} {
		fmt.Fprintf(&b, "billing/%s:1: undefined: x\n", f)
	}
	writeFiles(t, root, map[string]string{"out.txt": b.String()})
	out, code := wrap(t, root, "cat out.txt; exit 1")
	_, slice, found := strings.Cut(out, "[failing code")
	slice, _, _ = strings.Cut(slice, "[graphlume tee]")
	if code != 1 || !found || strings.Count(strings.TrimRight(slice, "\n"), "\n")+1 > 35 {
		t.Errorf("exit %d, %d lines:\n%s", code, strings.Count(slice, "\n"), out)
	}
	for _, want := range []string{">  150  ", "in function Settle (lines 3-305)", "     3  func Settle() error {", "in function ChargeCard", "in function RefundCard"} {
		if !strings.Contains(slice, want) {
			t.Errorf("lacks %q:\n%s", want, slice)
		}
	}
	if strings.Contains(slice, "retryCharge (lines") {
		t.Errorf("more than three definitions:\n%s", slice)
	}
}

// Output names paths; only files of the index are ever read for it.
func TestWrapReadsNothingOutsideTheIndex(t *testing.T) {
	root := hookProject(t)
	outside := t.TempDir()
	writeFiles(t, outside, map[string]string{"secret.go": "package s\n\nfunc S() string { return \"hunter2hunter2\" }\n"})
	writeFiles(t, root, map[string]string{"out.txt": outside + "/secret.go:3:1: bad\n../" + filepath.Base(outside) + "/secret.go:3:1: bad\n/etc/passwd:1:1: bad\n"})
	out, _ := wrap(t, root, "cat out.txt; exit 1")
	if strings.Contains(out, "hunter2") || strings.Contains(out, "failing code") || strings.Contains(out, "root:") {
		t.Errorf("%s", out)
	}
}

func TestWrapNeverShowsCodeThatMoved(t *testing.T) {
	root := hookProject(t)
	writeFiles(t, root, map[string]string{"out.txt": "billing/charge.go:5:1: bad\n",
		"billing/charge.go": "package billing\n\n// one\n// two\n// three\nfunc ChargeCard(amount int) error { return nil }\n"})
	if out, _ := wrap(t, root, "cat out.txt; exit 1"); strings.Contains(out, "failing code") || strings.Contains(out, "in ChargeCard") {
		t.Errorf("%s", out)
	}
}

func TestWrapArguments(t *testing.T) {
	root := isolate(t)
	if err := os.Mkdir(filepath.Join(root, IndexDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath("printf"); err != nil {
		t.Skip()
	}
	for _, c := range []struct {
		args []string
		out  string
		code int
	}{
		{[]string{"--", "printf", "<%s>", "a b", "it's", "$HOME", "*", "--help", ""}, "<a b><it's><$HOME><*><--help><>\n", 0},
		{[]string{"printf", "<%s>", "--always-tee", "-q"}, "<--always-tee><-q>\n", 0},
		{[]string{"--", "A=1 printf '%s' \"$((1+1))\" | cat"}, "2\n", 0},
		{[]string{"--", "true"}, "", 0},
		{[]string{"--", "false"}, "", 1},
		{[]string{"--", "exit 77"}, "", 77},
		{[]string{"--", "sh", "-c", "exit 130"}, "", 130},
	} {
		if out, code := wrap(t, root, c.args...); out != c.out || code != c.code {
			t.Errorf("%q: %q exit %d, want %q exit %d", c.args, out, code, c.out, c.code)
		}
	}
	if out, code := wrap(t, root, "--always-tee", "--max-tokens", "60", "--", "seq", "1", "500"); code != 0 ||
		!strings.Contains(out, "lines omitted") || !strings.Contains(out, "full output saved") {
		t.Errorf("exit %d: %s", code, out)
	}
}

// The rewritten command and the wrapper agree, end to end through a shell,
// with the real binary.
func TestRewrittenCommandRunsTheOriginal(t *testing.T) {
	parallelTest(t)
	if runtime.GOOS == "windows" || testing.Short() {
		t.Skip("builds the binary")
	}
	root := hookProject(t)
	bin := graphlumeBinary(t)
	writeFiles(t, root, map[string]string{".graphlume/pipeline.toml": "wrap_commands = [\"printf\", \"./check\"]\n", "check": "#!/bin/sh\nprintf '%s' \"$V\"\nexit 7\n"})
	if err := os.Chmod(filepath.Join(root, "check"), 0o700); err != nil { //nolint:gosec // G302: a script the test runs
		t.Fatal(err)
	}
	sh := func(command string) (string, int) {
		c := exec.Command("sh", "-c", command)
		c.Dir = root
		c.Env = append(os.Environ(), "PATH="+filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"), "SHELL=/bin/sh")
		b, _ := c.CombinedOutput()
		return strings.TrimRight(string(b), "\n"), c.ProcessState.ExitCode()
	}
	for _, command := range []string{`printf '%s|' 'a b' "c" d\ e --help "it's"`, `cd billing && printf '%s' ok`, `V='x y' ./check`, `printf '%s\n' *.mod 2>&1`} {
		c := exec.Command(bin, "hook", "pre-tool")
		c.Stdin = strings.NewReader(preToolEvent(t, root, "Bash", map[string]any{"command": command}))
		c.Env = append(os.Environ(), "PATH="+filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
		b, err := c.Output()
		if err != nil || len(b) == 0 {
			t.Errorf("%s: %v %q", command, err, b)
			continue
		}
		_, rest, _ := strings.Cut(string(b), `"command":"`)
		rest, _, _ = strings.Cut(rest, `"}}`)
		rewritten := strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(rest)
		if !strings.Contains(rewritten, "graphlume hook wrap -- ") {
			t.Errorf("%s became %s", command, rewritten)
		}
		wantOut, wantCode := sh(command)
		gotOut, gotCode := sh(rewritten)
		gotOut, _, _ = strings.Cut(gotOut, "\n[graphlume tee]")
		if gotOut != wantOut || gotCode != wantCode {
			t.Errorf("%s\n became %s\n got  %q exit %d\n want %q exit %d", command, rewritten, gotOut, gotCode, wantOut, wantCode)
		}
	}
}

// A command run in a folder that is not a project leaves nothing there, and
// one run below the project's root names its log so that it can be opened.
func TestWrapKeepsLogsInTheProjectOnly(t *testing.T) {
	other := isolate(t)
	t.Chdir(other)
	out, _, code := execute("", "hook", "wrap", "--", "echo x; exit 4")
	if code != 4 || !strings.Contains(out, "x\n") || !strings.Contains(out, "not in a project") {
		t.Errorf("exit %d: %s", code, out)
	}
	if e, _ := os.ReadDir(other); len(e) != 0 {
		t.Errorf("left %v", e)
	}
	root := hookProject(t)
	t.Chdir(filepath.Join(root, "billing"))
	out, _, code = execute("", "hook", "wrap", "--", "echo x; exit 4")
	_, log, found := strings.Cut(strings.TrimSpace(out), "credentials redacted: ")
	if b, err := os.ReadFile(log); code != 4 || !found || !filepath.IsAbs(log) || err != nil || string(b) != "x\n" {
		t.Errorf("exit %d, %v:\n%s", code, err, out)
	}
}

// The wrapper's shell reads no startup file: one could change what runs.
func TestWrapReadsNoShellStartupFile(t *testing.T) {
	root := isolate(t)
	for _, f := range []string{".zshenv", ".bashrc", ".profile", "env"} {
		writeFiles(t, root, map[string]string{f: "echo STARTUP\n"})
	}
	t.Setenv("ZDOTDIR", root)
	t.Setenv("BASH_ENV", filepath.Join(root, "env"))
	t.Setenv("SHELL", "/bin/zsh")
	for _, args := range [][]string{{"--", "echo", "hi"}, {"--", "echo hi; true"}} {
		if out, code := wrap(t, root, args...); out != "hi\n" || code != 0 {
			t.Errorf("%q: exit %d %q", args, code, out)
		}
	}
}

// TestExecIsHookWrap: graphlume exec prints what hook wrap prints, and exits
// with the command's code, outside any project too.
func TestExecIsHookWrap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX commands")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	args := []string{"--", "sh", "-c", `printf -- '--- PASS: TestA (0.00s)\nboom\n'; exit 5`}
	want, _, wantCode := execute(dir, append([]string{"hook", "wrap"}, args...)...)
	got, errOut, code := execute(dir, append([]string{"exec"}, args...)...)
	log := regexp.MustCompile(`\.graphlume/tee/\S+`)
	got, want = log.ReplaceAllString(got, "LOG"), log.ReplaceAllString(want, "LOG")
	if code != 5 || code != wantCode || errOut != "" || got != want || !strings.Contains(got, "boom") || strings.Contains(got, "PASS: TestA") {
		t.Errorf("exec: exit %d, stderr %q\n%s\nhook wrap: exit %d\n%s", code, errOut, got, wantCode, want)
	}
}
