package cli

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

// tickOnDemand makes heartbeat and live-line tickers tick only when the test
// sends, so what is printed does not depend on how busy the machine is.
func tickOnDemand(t *testing.T) chan time.Time {
	t.Helper()
	ticks := make(chan time.Time)
	prev := heartbeatTicker
	heartbeatTicker = func(time.Duration) (<-chan time.Time, func()) { return ticks, func() {} }
	t.Cleanup(func() { heartbeatTicker = prev })
	return ticks
}

func step(ix indexer.Indexer, dir string) indexer.Step {
	return indexer.Step{Indexer: ix, Project: indexer.Project{Dir: dir}}
}

// TestCompilerProgressCountsWhatFinished: the count is of finished runs, in the
// order they finish; a run that started last and finished first is "1 of 3".
func TestCompilerProgressCountsWhatFinished(t *testing.T) {
	tickOnDemand(t)
	var out lockedBuffer
	p := newCompilerProgress(&UI{w: &out})
	web, task, wh := step("scip-typescript", "frontend/web-app"), step("scip-python", "backend/task"), step("scip-typescript", "frontend/wh-app")
	p.started(web, 3)
	p.started(task, 3)
	p.started(wh, 3)
	p.finished(wh, 3, 2590*time.Millisecond, nil)
	p.finished(task, 3, 8*time.Minute+36*time.Second, errors.New("exit status 1\nlong stderr"))
	p.finished(web, 3, 7*time.Minute, nil)
	p.stop()
	got := out.String()
	for _, want := range []string{
		"Running scip-typescript on frontend/web-app",
		"1 of 3 done: scip-typescript on frontend/wh-app (2.59s)",
		"2 of 3 done: scip-python on backend/task failed after 8m36s: exit status 1",
		"3 of 3 done: scip-typescript on frontend/web-app (7m0s)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "long stderr") {
		t.Error("a failure printed more than its first line")
	}
}

// TestCompilerProgressSaysWhatIsStillRunning: without a terminal, every tick
// prints the count and what is still running, longest first.
func TestCompilerProgressSaysWhatIsStillRunning(t *testing.T) {
	ticks := tickOnDemand(t)
	var out lockedBuffer
	p := newCompilerProgress(&UI{w: &out})
	web, task := step("scip-typescript", "frontend/web-app"), step("scip-python", "backend/task")
	p.started(web, 2)
	time.Sleep(5 * time.Millisecond) // web-app has been running longer
	p.started(task, 2)
	ticks <- time.Now()
	waitForCount(t, &out, "still running:", 1)
	p.finished(task, 2, time.Second, nil)
	ticks <- time.Now()
	waitForCount(t, &out, "still running:", 2)
	p.finished(web, 2, time.Second, nil)
	ticks <- time.Now() // nothing runs: prints nothing
	p.stop()
	got := out.String()
	if n := strings.Count(got, "still running:"); n != 2 {
		t.Fatalf("three ticks, two with work running, printed %d status line(s):\n%s", n, got)
	}
	first := got[strings.Index(got, "0 of 2 done; still running:"):]
	first = first[:strings.IndexByte(first, '\n')]
	if strings.Index(first, "web-app") > strings.Index(first, "backend/task") {
		t.Errorf("first status line %q: want 0 of 2 done, web-app (longest) first\n%s", first, got)
	}
	if !strings.Contains(got, "1 of 2 done; still running: scip-typescript on frontend/web-app") {
		t.Errorf("second status line missing:\n%s", got)
	}
}

// TestCompilerProgressRedrawsOneLineOnATerminal: on a terminal the status is
// one line rewritten in place with a spinner, and it is cleared before each
// permanent line and at the end, so nothing is left half-drawn.
func TestCompilerProgressRedrawsOneLineOnATerminal(t *testing.T) {
	ticks := tickOnDemand(t)
	var out lockedBuffer
	p := newCompilerProgress(&UI{w: &out, color: true})
	web := step("scip-typescript", "frontend/web-app")
	p.started(web, 1)
	ticks <- time.Now()
	waitForCount(t, &out, "still running:", 2)
	ticks <- time.Now()
	waitForCount(t, &out, "still running:", 3)
	p.finished(web, 1, time.Second, nil)
	p.stop()
	got := out.String()
	if n := strings.Count(got, "0 of 1 done; still running: scip-typescript on frontend/web-app"); n < 3 {
		t.Errorf("status drawn %d time(s), want once per print and tick:\n%q", n, got)
	}
	if !strings.Contains(got, ansiClear+ansiGreen+"✔") {
		t.Errorf("the done line was not printed over a cleared status line:\n%q", got)
	}
	if !strings.HasSuffix(got, ansiClear) && !strings.HasSuffix(got, "\n") {
		t.Errorf("output ends with a status line still drawn:\n%q", got[len(got)-40:])
	}
	if strings.Count(got, "\n") != 2 {
		t.Errorf("redraws must not add lines: got %d newlines:\n%q", strings.Count(got, "\n"), got)
	}
}

// TestCompilerProgressNamesTheWorkAfterTheRuns: importing what the indexers
// wrote takes minutes on a large repository and printed nothing.
func TestCompilerProgressNamesTheWorkAfterTheRuns(t *testing.T) {
	ticks := tickOnDemand(t)
	var out lockedBuffer
	p := newCompilerProgress(&UI{w: &out})
	p.phaseStarted("Importing scip-python's index of backend/task (1 of 2)")
	ticks <- time.Now()
	waitForCount(t, &out, "(1 of 2)", 2)
	p.stop()
	got := out.String()
	if n := strings.Count(got, "Importing scip-python's index of backend/task (1 of 2)"); n != 2 {
		t.Errorf("phase printed %d time(s), want once and once more on the tick:\n%s", n, got)
	}
}

// TestWhileRunningShowsElapsedTime: a phase with no progress of its own still
// says it is running.
func TestWhileRunningShowsElapsedTime(t *testing.T) {
	ticks := tickOnDemand(t)
	var out lockedBuffer
	stop := whileRunning(&UI{w: &out}, "Type-checking Go packages")
	ticks <- time.Now()
	waitForCount(t, &out, "Type-checking Go packages (", 1)
	stop()
	if !strings.Contains(out.String(), "Type-checking Go packages (") {
		t.Errorf("no status line:\n%s", out.String())
	}
}

// waitForCount waits until out holds n copies of s: a tick is taken by the
// ticker goroutine before it prints, so the test waits for the print itself.
func waitForCount(t *testing.T, out *lockedBuffer, s string, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for strings.Count(out.String(), s) < n {
		if time.Now().After(deadline) {
			t.Fatalf("waited 10s for %d x %q:\n%s", n, s, out.String())
		}
		time.Sleep(time.Millisecond)
	}
}

// TestRedrawsLeaveNoBareEraseSegments: written erase-then-return, every
// redraw left "\x1b[2K" as a segment of its own when output is split on
// carriage returns, which a log or pty reader then shows as repeated lines.
func TestRedrawsLeaveNoBareEraseSegments(t *testing.T) {
	ticks := tickOnDemand(t)
	var out lockedBuffer
	p := newCompilerProgress(&UI{w: &out, color: true})
	web := step("scip-typescript", "frontend/web-app")
	p.started(web, 1)
	for i := 0; i < 5; i++ {
		ticks <- time.Now()
	}
	waitForCount(t, &out, "still running:", 6)
	p.finished(web, 1, time.Second, nil)
	p.stop()
	text := guardText([]byte(strings.TrimSuffix(out.String(), ansiClear)))
	for _, seg := range strings.FieldsFunc(text, func(r rune) bool { return r == '\r' || r == '\n' }) {
		if strings.TrimSpace(seg) == "\x1b[2K" {
			t.Fatalf("a bare erase sequence is a segment of its own:\n%q", out.String())
		}
	}
}

// TestStatusFitsTheTerminalWidth: a status wider than the terminal wraps, and
// each redraw then leaves the wrapped rows behind.
func TestStatusFitsTheTerminalWidth(t *testing.T) {
	ticks := tickOnDemand(t)
	var out lockedBuffer
	p := newCompilerProgress(&UI{w: &out, color: true})
	p.live.width = func() int { return 40 }
	p.started(step("scip-python", "backend/python/a-very-long-service-name-indeed"), 3)
	ticks <- time.Now()
	waitForCount(t, &out, "still running:", 2)
	p.stop()
	for _, seg := range strings.Split(guardText([]byte(out.String())), "\r") {
		if !strings.Contains(seg, "still running:") {
			continue
		}
		visible := strings.NewReplacer("\x1b[2K", "", "\x1b[36m", "", "\x1b[0m", "").Replace(seg)
		if n := len([]rune(visible)); n > 40 {
			t.Errorf("status is %d columns on a 40-column terminal: %q", n, visible)
		}
		if !strings.HasSuffix(visible, "…") {
			t.Errorf("a cut status does not say it was cut: %q", visible)
		}
	}
}

// TestAnEmptyPrintDoesNotEraseAlone: a phase start prints nothing permanent on
// a terminal, and erasing before the redraw left a bare erase segment.
func TestAnEmptyPrintDoesNotEraseAlone(t *testing.T) {
	tickOnDemand(t)
	var out lockedBuffer
	p := newCompilerProgress(&UI{w: &out, color: true})
	p.started(step("scip-python", "a"), 1)
	p.phaseStarted("Importing")
	p.phaseStarted("Applying")
	p.stop()
	// stop's own erase is the last thing written, and the next line of output
	// overwrites it; every erase before it must be followed by text.
	text := guardText([]byte(strings.TrimSuffix(out.String(), ansiClear)))
	for _, seg := range strings.FieldsFunc(text, func(r rune) bool { return r == '\r' || r == '\n' }) {
		if strings.TrimSpace(seg) == "\x1b[2K" {
			t.Fatalf("a bare erase sequence is a segment of its own:\n%q", out.String())
		}
	}
}
