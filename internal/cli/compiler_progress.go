package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"golang.org/x/term"
)

// compilerProgress reports the compiler indexers resolve runs.
//
// They run several at a time, so the order they start in is not the order
// they finish in. What a person watching needs follows from that: a count of
// how many have FINISHED (a "[14/14] Running" printed first read as nearly
// done), and, while any is still running, a sign that it is and what it is
// (scip-typescript on a large frontend ran for minutes without a word, and
// people pressed Enter to see whether it had hung).
//
// On a terminal that sign is one status line, redrawn every second with a
// spinner, the count and the longest-running indexers. Without one (a CI log)
// a line is printed every heartbeatEvery instead, since a redrawn line would
// fill the log.
type compilerProgress struct {
	ui   *UI
	live *liveLine

	mu      sync.Mutex
	running map[string]time.Time
	done    int
	total   int

	// phase is the work after the runs (importing, applying), shown with
	// its elapsed time once nothing runs.
	phase      string
	phaseBegan time.Time
}

func newCompilerProgress(ui *UI) *compilerProgress {
	p := &compilerProgress{ui: ui, running: map[string]time.Time{}}
	p.live = newLiveLine(ui.w, ui.color, p.status)
	return p
}

func stepLabel(step indexer.Step) string {
	return fmt.Sprintf("%s on %s", step.Indexer, step.Project.Dir)
}

// started records a run that has begun.
func (p *compilerProgress) started(step indexer.Step, total int) {
	p.mu.Lock()
	p.running[stepLabel(step)] = time.Now()
	if total > p.total {
		p.total = total
	}
	p.mu.Unlock()
	p.live.print(func(w io.Writer) { p.ui.infoTo(w, "Running %s", stepLabel(step)) })
}

// finished records a run that has ended. total is the number of runs, which
// the indexer package reports with each one.
func (p *compilerProgress) finished(step indexer.Step, total int, d time.Duration, err error) {
	p.mu.Lock()
	delete(p.running, stepLabel(step))
	p.done++
	if total > p.total {
		p.total = total
	}
	done := p.done
	p.mu.Unlock()
	if err != nil && errors.Is(err, context.Canceled) {
		return // stopped, not failed: the command says it was stopped
	}
	p.live.print(func(w io.Writer) {
		if err != nil {
			p.ui.warnTo(w, "%d of %d done: %s failed after %s: %s", done, total, stepLabel(step), roundForPeople(d), firstLine(err.Error()))
			return
		}
		p.ui.successTo(w, "%d of %d done: %s (%s)", done, total, stepLabel(step), roundForPeople(d))
	})
}

// reused reports an index taken from the cache: nothing ran.
func (p *compilerProgress) reused(step indexer.Step) {
	p.live.print(func(w io.Writer) {
		p.ui.successTo(w, "%s: reused its earlier index (nothing it reads has changed)", stepLabel(step))
	})
}

// phaseStarted names the work under way after the runs. A terminal shows it
// on the status line; elsewhere it is printed once, and the heartbeat repeats
// it with its elapsed time.
func (p *compilerProgress) phaseStarted(what string) {
	p.mu.Lock()
	p.phase, p.phaseBegan = what, time.Now()
	p.mu.Unlock()
	p.live.print(func(w io.Writer) {
		if !p.live.redraws {
			_, _ = fmt.Fprintf(w, "  %s\n", what)
		}
	})
}

// stop clears the status line; call it once the indexers have returned.
func (p *compilerProgress) stop() { p.live.stop() }

// status is the status line's text, or "" while nothing runs.
func (p *compilerProgress) status(now time.Time) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.running) == 0 {
		if p.phase == "" {
			return ""
		}
		return fmt.Sprintf("%s (%s)", p.phase, now.Sub(p.phaseBegan).Round(time.Second))
	}
	type run struct {
		label string
		dur   time.Duration
	}
	runs := make([]run, 0, len(p.running))
	for l, began := range p.running {
		runs = append(runs, run{l, now.Sub(began)})
	}
	sort.Slice(runs, func(i, j int) bool {
		if runs[i].dur != runs[j].dur {
			return runs[i].dur > runs[j].dur
		}
		return runs[i].label < runs[j].label
	})
	show := 3
	if p.live.redraws {
		// One terminal line: the longest-running one by name.
		show = 1
	}
	names := make([]string, 0, show)
	for i, r := range runs {
		if i == show {
			break
		}
		names = append(names, fmt.Sprintf("%s (%s)", r.label, roundForPeople(r.dur)))
	}
	line := fmt.Sprintf("%d of %d done; still running: %s", p.done, p.total, strings.Join(names, ", "))
	if more := len(runs) - len(names); more > 0 {
		line += fmt.Sprintf(" and %d more", more)
	}
	return line
}

// liveLine keeps one status line alive while work runs.
//
// On a terminal (redraws) it is redrawn in place every liveEvery with a
// spinner; permanent lines are printed above it. Elsewhere the status is
// printed as its own line every heartbeatEvery. The ticker starts with the
// first status and stops with stop.
type liveLine struct {
	w       io.Writer
	redraws bool
	status  func(time.Time) string
	// width reports the terminal's columns, 0 when unknown.
	width func() int

	mu       sync.Mutex
	shown    bool
	frame    int
	stopBeat func()
}

// liveEvery is how often a terminal status line is redrawn: often enough
// that the spinner reads as moving, the same pace as every other loader.
var liveEvery = 100 * time.Millisecond

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func newLiveLine(w io.Writer, terminal bool, status func(time.Time) string) *liveLine {
	return &liveLine{w: w, redraws: terminal, status: status, width: func() int { return terminalWidth(w) }}
}

// terminalWidth is the column count of w when it is a terminal, else 0.
func terminalWidth(w io.Writer) int {
	f, ok := w.(interface{ Fd() uintptr })
	if !ok {
		return 0
	}
	cols, _, err := term.GetSize(int(f.Fd()))
	if err != nil {
		return 0
	}
	return cols
}

// truncateRunes shortens s to at most n runes, ending in "…" when cut.
func truncateRunes(s string, n int) string {
	if n <= 1 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// print writes permanent output, keeping the status line below it, and
// starts the ticker if it is not running.
func (l *liveLine) print(write func(io.Writer)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var permanent bytes.Buffer
	write(&permanent)
	if permanent.Len() > 0 {
		// Erase only when something replaces the status: draw erases
		// for itself, and an erase with nothing after it is noise.
		l.clear()
		_, _ = l.w.Write(permanent.Bytes())
	}
	l.draw(time.Now())
	if l.stopBeat == nil {
		l.stopBeat = l.beat()
	}
}

// clear removes the status line. Called with l.mu held.
func (l *liveLine) clear() {
	if l.shown {
		_, _ = io.WriteString(l.w, ansiClear)
		l.shown = false
	}
}

// draw shows the status line on a terminal. Called with l.mu held.
func (l *liveLine) draw(now time.Time) {
	if !l.redraws {
		return
	}
	s := l.status(now)
	if s == "" {
		return
	}
	l.frame = (l.frame + 1) % len(spinnerFrames)
	// One terminal row, always: a status wider than the terminal wraps, and
	// the carriage return then redraws only the last row, leaving the rest
	// behind on every tick.
	if w := l.width(); w > 0 {
		s = truncateRunes(s, w-3)
	}
	_, _ = fmt.Fprintf(l.w, "%s%s%s %s%s", ansiClear, ansiCyan, spinnerFrames[l.frame], ansiReset, s)
	l.shown = true
}

func (l *liveLine) beat() (stop func()) {
	every := heartbeatEvery
	if l.redraws {
		every = liveEvery
	}
	done := make(chan struct{})
	finished := make(chan struct{})
	ticks, stopTicker := heartbeatTicker(every)
	go func() {
		defer close(finished)
		defer stopTicker()
		for {
			select {
			case <-done:
				return
			case now := <-ticks:
				l.mu.Lock()
				if l.redraws {
					l.draw(now)
				} else if s := l.status(time.Now()); s != "" {
					_, _ = fmt.Fprintf(l.w, "  %s\n", s)
				}
				l.mu.Unlock()
			}
		}
	}()
	return func() { close(done); <-finished }
}

// stop ends the ticker and clears the status line.
func (l *liveLine) stop() {
	l.mu.Lock()
	stopBeat := l.stopBeat
	l.stopBeat = nil
	l.mu.Unlock()
	if stopBeat != nil {
		stopBeat()
	}
	l.mu.Lock()
	l.clear()
	l.mu.Unlock()
}

// whileRunning shows "<what> (<elapsed>)" as a live line until the returned
// function is called: for a phase with no progress of its own to report.
func whileRunning(ui *UI, what string) (stop func()) {
	began := time.Now()
	l := newLiveLine(ui.w, ui.color, func(now time.Time) string {
		return fmt.Sprintf("%s (%s)", what, roundForPeople(now.Sub(began)).Round(time.Second))
	})
	l.print(func(io.Writer) {})
	return l.stop
}

// roundForPeople rounds a duration to what a person reads: hundredths of a
// second under a minute, whole seconds above.
func roundForPeople(d time.Duration) time.Duration {
	if d >= time.Minute {
		return d.Round(time.Second)
	}
	return d.Round(10 * time.Millisecond)
}

// firstLine is the first line of s: an indexer's error can carry its whole
// stderr, and the progress line is one line.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

// hasGoFiles reports whether the index holds Go, so a live line is shown only
// for a type check that will run.
func hasGoFiles(ctx context.Context, reg *registry.Registry, runID int64) bool {
	counts, err := reg.LanguageCounts(ctx, runID)
	return err == nil && counts["go"] > 0
}

// busy shows "<what> (<elapsed>)" as a live spinner line on w while slow
// work with no progress of its own runs, and returns the function that
// clears it. It draws only at a terminal and never under --quiet or --json:
// piped and machine-read output stay exactly as they were.
func busy(w io.Writer, g *Global, what string) (stop func()) {
	if g == nil || g.Quiet || g.JSON || !colorSupported(w) {
		return func() {}
	}
	return whileRunning(NewUI(w), what)
}

// busyOn is busy for a writer with no Global to ask (stdout carrying data,
// a helper below the command): it draws only when w is a terminal.
func busyOn(w io.Writer, what string) (stop func()) {
	if !colorSupported(w) {
		return func() {}
	}
	return whileRunning(NewUI(w), what)
}

// busySteps is busy for work in named stages: each step replaces the line
// before it, and stop clears whichever is showing (safe to defer, and to
// call twice).
type busySteps struct {
	w   io.Writer
	g   *Global
	end func()
}

func newBusySteps(w io.Writer, g *Global) *busySteps {
	return &busySteps{w: w, g: g, end: func() {}}
}

func (b *busySteps) step(what string) {
	b.end()
	b.end = busy(b.w, b.g, what)
}

func (b *busySteps) stop() {
	b.end()
	b.end = func() {}
}
