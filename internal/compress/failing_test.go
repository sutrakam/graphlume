package compress

import (
	"fmt"
	"strings"
	"testing"
)

func TestFailingLines(t *testing.T) {
	for _, l := range []string{
		"not ok 12 - rejects a bad token", "    not ok 3", "ValueError: bad value", "KeyError: 'x'", "ModuleNotFoundError: No module named 'a'",
		"npm ERR! code ELIFECYCLE", "npm error code E404", "    ✕ refuses a double refund (5 ms)", "EACCES: permission denied, open 'dist/x.js'",
		"sh: foo: command not found", "CONFLICT (content): Merge conflict in a.go", "thread 'main' panicked at src/main.rs:2:5:",
		"Segmentation fault (core dumped)", "the request timed out", "3 errors", "Found 3 errors in 2 files.", "--- FAIL: TestX (0.00s)",
		"    pay_test.go:88: want 200 got 500", "FAIL\tgithub.com/a/b\t0.1s", "src/a.ts(1,5): error TS2345: no", "error[E0308]: mismatched types",
		"ERROR db down", "FATAL giving up", "fatal: not a git repository", "E   assert 1 == 2", "error_test.go:12: undefined: x",
		"ld: symbol(s) not found for architecture arm64", "make: *** [all] Error 1", "java.lang.NullPointerException: x", "Traceback (most recent call last):",
		"1 failed, 220 passed", "10 failed", "# fail 1", "  1 failing", "AssertionError: expected 2 to equal 1", "Error: 0x80070005", "10 errors",
		"rm: x: No such file or directory", "server v1.0 failed to load", "failed=1 skipped=0", "tests/test_a.py::test_b FAILED",
		"  ● Refunds › refuses a double refund", "ERROR: 0 rows were written", "panic: runtime error: index out of range",
	} {
		if !Failing(l) {
			t.Errorf("not taken for a failure: %q", l)
		}
	}
	for _, l := range []string{
		"0 errors", "0 failed", "Tests: 0 failed, 220 passed", "Found 0 errors.", "no errors found", "    0 Error(s)", "# fail 0", "failures: 0",
		"test result: ok. 12 passed; 0 failed; 0 ignored", "ok=3 changed=1 unreachable=0 failed=0 skipped=0", "✖ 0 problems (0 errors, 0 warnings)"[4:],
		"compiling error_test.go", "ok  \tgithub.com/pkg/errors\t0.1s", "cc -c src/failed.c -o failed.o", "copying https://x.dev/error/404",
		"func open() (*os.File, error) {", "\treturn nil, err", "WARNING: 3 tables were slow", "warning: unused variable", "npm warn deprecated x@1", "step 12 of migration",
		"Compiling error-chain v0.12.4", "Finished in 0.2s",
	} {
		if Failing(l) {
			t.Errorf("taken for a failure: %q", l)
		}
	}
}

func filler(n int, tag string) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "%s %04d applied to table_%d\n", tag, i, i)
	}
	return b.String()
}

// One line that matters, in the middle of a long output, is shown.
func TestBudgetKeepsTheFailureInTheMiddle(t *testing.T) {
	for _, l := range []string{"not ok 12 - rejects a bad token", "ValueError: bad value", "ModuleNotFoundError: No module named 'a'", "npm ERR! code 1",
		"    ✕ refuses a double refund (5 ms)", "EACCES: permission denied, open 'dist/x.js'", "sh: foo: command not found",
		"CONFLICT (content): Merge conflict in a.go", "thread 'main' panicked at src/main.rs:2:5:", "Segmentation fault", "it timed out", "3 errors",
		"WARNING: 14 rows of table_401 were dropped"} {
		got := Run(filler(400, "step")+l+"\n"+filler(400, "stage"), Options{})
		if !strings.Contains(got, strings.TrimSpace(l)) || Tokens(got) > 1200 {
			t.Errorf("%q is missing, or %d tokens", l, Tokens(got))
		}
	}
}

func TestBudgetRanksFailuresAboveWarnings(t *testing.T) {
	var b strings.Builder
	b.WriteString(filler(300, "step"))
	for i := range 60 {
		fmt.Fprintf(&b, "warning: field_%d is deprecated\nstep %d checked errors/failed_%d.go, 0 errors\n", i, i, i)
	}
	b.WriteString("KeyError: 'the_cause'\n" + filler(300, "stage"))
	got := Run(b.String(), Options{})
	if !strings.Contains(got, "KeyError: 'the_cause'") || strings.Contains(got, "0 errors") || strings.Contains(got, "tell of a failure") {
		t.Errorf("%s", got)
	}
	if !strings.Contains(got, "warning: field_0 ") {
		t.Errorf("the room left did not go to warnings:\n%s", got)
	}
}

// What does not fit is counted, and a line too long to fit does not stop the
// shorter ones after it.
func TestBudgetCountsTheFailuresLeftOut(t *testing.T) {
	var b strings.Builder
	b.WriteString(filler(300, "step"))
	for i := range 120 {
		fmt.Fprintf(&b, "ValueError: number %03d of the many\n", i)
	}
	b.WriteString(filler(300, "stage"))
	got := Run(b.String(), Options{})
	shown := strings.Count(got, "ValueError: number")
	if shown == 0 || !strings.Contains(got, fmt.Sprintf("[%d of the lines left out tell of a failure]", 120-shown)) || Tokens(got) > 1200 {
		t.Errorf("%d shown, %d tokens:\n%s", shown, Tokens(got), got)
	}
}

func TestTAPPassesAreNotShown(t *testing.T) {
	var b strings.Builder
	b.WriteString("TAP version 13\n")
	for i := range 150 {
		fmt.Fprintf(&b, "ok %d - handles case %d of the errors: suite\n", i+1, i)
	}
	b.WriteString("not ok 151 - rejects a bad token\n  ---\n  got: 200\n  want: 401\n  ...\nok 152 - skipped one # SKIP no network\n1..152\n# fail 1\n")
	got := Run(b.String(), Options{MaxTokens: 200})
	for _, w := range []string{"not ok 151", "got: 200", "want: 401", "# fail 1", "150 passing tests", "1 skipped tests"} {
		if !strings.Contains(got, w) {
			t.Errorf("%q is missing:\n%s", w, got)
		}
	}
	if strings.Contains(got, "\nok ") || strings.Contains(got, "omitted") {
		t.Errorf("%s", got)
	}
	// Bats writes no dash; without a plan such a line is somebody's words.
	if got := Run("1..2\nok 1 adds\nok 2 divides\n", Options{}); strings.Contains(got, "adds") {
		t.Errorf("%s", got)
	}
	if got := Run("ok 3 files were copied\n", Options{}); got != "ok 3 files were copied" {
		t.Errorf("%s", got)
	}
}

// An output too long to be read whole still shows the failure in the part
// that is not.
func TestALongOutputShowsTheFailureInItsMiddle(t *testing.T) {
	got := Run(filler(30000, "step")+"ValueError: the cause\n"+filler(60000, "stage"), Options{})
	if !strings.Contains(got, "ValueError: the cause") || Tokens(got) > 1200 {
		t.Errorf("%s", got)
	}
	// Shown and omitted lines add up to the lines there were.
	n := 0
	for _, l := range strings.Split(got, "\n") {
		k := 1
		if m := omitted.FindStringSubmatch(l); m != nil {
			_, _ = fmt.Sscanf(m[1], "%d", &k)
		}
		n += k
	}
	if n != 90001 {
		t.Errorf("%d lines, want 90001", n)
	}
}

// Every file of a diff is shown whole or named.
func TestADiffNamesTheFilesNotShownWhole(t *testing.T) {
	var b strings.Builder
	b.WriteString("diff --git a/first.go b/first.go\n--- a/first.go\n+++ b/first.go\n@@ -1 +1 @@\n-a\n+b\n")
	for i := range 20 {
		fmt.Fprintf(&b, "diff --git a/dir/file%02d.go b/dir/file%02d.go\n--- a/dir/file%02d.go\n+++ b/dir/file%02d.go\n@@ -1,60 +1,60 @@\n", i, i, i, i)
		for k := range 60 {
			fmt.Fprintf(&b, "+\terror %d of the changed lines\n", k)
		}
	}
	for _, args := range [][]string{{"git", "diff"}, {"git", "show", "HEAD"}} {
		got := Run(b.String(), Options{Args: args})
		for i := range 19 { // the last one fits at the end, whole
			if !strings.Contains(got[strings.LastIndex(got, "\n["):], fmt.Sprintf("dir/file%02d.go", i)) {
				t.Errorf("file%02d.go is not named:\n%s", i, got[max(0, len(got)-900):])
			}
		}
		if Tokens(got) > 1200 || !strings.Contains(got, "\n[changes left out of 19 files: ") {
			t.Errorf("%d tokens:\n%s", Tokens(got), got[max(0, len(got)-900):])
		}
	}
	// More names than there is room for are counted, and one too long to be
	// read whole still gives its names.
	got := Run(strings.Repeat(b.String(), 60), Options{Args: []string{"git", "diff"}, MaxTokens: 100})
	if Tokens(got) > 100 || !strings.Contains(got, " more]") {
		t.Errorf("%d tokens:\n%s", Tokens(got), got)
	}
	if got := Run("diff --git a/a b/a\n+x\n", Options{Args: []string{"git", "diff"}}); strings.Contains(got, "left out") {
		t.Errorf("%s", got)
	}
}

func TestChangedFile(t *testing.T) {
	for header, want := range map[string]string{
		"diff --git a/x/y.go b/x/y.go": "x/y.go", "diff --git a/old b/new name": "new name", "diff --cc x.go": "x.go",
		"diff --combined x.go": "x.go", "diff --git x/y.go x/y.go": "x/y.go", `diff --git "a/\303\251" "b/\303\251"`: `\303\251`,
	} {
		if got := changedFile(header); got != want {
			t.Errorf("%s: %q, want %q", header, got, want)
		}
	}
}

func BenchmarkSkim(b *testing.B) {
	s := filler(100000, "step")
	b.SetBytes(int64(len(s)))
	for b.Loop() {
		_, _ = Skim(strings.NewReader(s), nil)
	}
}
