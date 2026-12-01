package compress

import (
	"fmt"
	"strings"
	"testing"
)

// Whatever is dropped is a line nobody needs, or is counted.
func TestLinesThatMeanSomethingAreNotDropped(t *testing.T) {
	for _, s := range []string{
		"- migrating table users: DROPPED 4 rows...", "| waiting for lock...", "         45.2% src/a.go UNCOVERED", "100%         src/b.go",
		"-------- 72% coverage, required 80, gate not met", "SSS", "xx", "..", "======= 45% of budget used", "#### 90% done with errors",
	} {
		if got := run("a\n" + s + "\nb"); got != "a\n"+s+"\nb" {
			t.Errorf("%q became %q", s, got)
		}
	}
}

func TestUnterminatedEscapesHideNoLines(t *testing.T) {
	for _, esc := range []string{"\x1b]0;title", "\x1bP1;2", "\x1b_x", "\x1b^x"} {
		if got := run("start\n" + esc + "\nERROR lost 1\nlast"); !strings.Contains(got, "ERROR lost 1") || !strings.Contains(got, "start") || !strings.Contains(got, "last") {
			t.Errorf("%q: %q", esc, got)
		}
	}
}

func TestSkippedTestsAreNotCalledPassing(t *testing.T) {
	got := run("--- SKIP: TestA (0.00s)\n--- PASS: TestB (0.00s)\n--- SKIP: TestC (0.00s)\nPASS")
	if !strings.Contains(got, "1 passing") || !strings.Contains(got, "2 skipped") {
		t.Errorf("%q", got)
	}
}

func TestCoverageFiguresStay(t *testing.T) {
	var b strings.Builder
	for i := range 20 {
		fmt.Fprintf(&b, "ok  \tm/p%d\t0.1s\tcoverage: %d.0%% of statements\n", i, i)
	}
	got := run(b.String())
	for i := range 20 {
		if !strings.Contains(got, fmt.Sprintf("coverage: %d.0%%", i)) {
			t.Errorf("p%d's figure is gone:\n%s", i, got)
		}
	}
}

func TestEveryDroppedLineIsCounted(t *testing.T) {
	got := run("=== RUN   TestA\n⠋ building\n[=====>    ] 45%\n10%\r50%\r100% done\nend")
	if !strings.Contains(got, "5 status lines") || !strings.Contains(got, "100% done") {
		t.Errorf("%q", got)
	}
}

func TestOneEndlessLineIsCountedInBytes(t *testing.T) {
	got := run(strings.Repeat("word ", 1<<20))
	if strings.Contains(got, "0 lines omitted") || !strings.Contains(got, "bytes omitted") {
		t.Errorf("%.200q", got)
	}
}
