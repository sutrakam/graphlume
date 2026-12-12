package pipeline

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// pathParseCounter counts the parses of one path through an inner registry,
// and reports the inner registry's wall-clock allowance.
type pathParseCounter struct {
	parse.Registry
	path   string
	parses atomic.Int64
}

func (c *pathParseCounter) ForLanguage(language string) parse.Parser {
	p := c.Registry.ForLanguage(language)
	if p == nil {
		return nil
	}
	return pathCountedParser{Parser: p, owner: c}
}

func (c *pathParseCounter) ParseAllowance(language string, srcLen int) time.Duration {
	d, _ := parse.ParseAllowance(c.Registry, language, srcLen)
	return d
}

type pathCountedParser struct {
	parse.Parser
	owner *pathParseCounter
}

func (p pathCountedParser) Parse(ctx context.Context, path string, src []byte) (*parse.Result, error) {
	if path == p.owner.path {
		p.owner.parses.Add(1)
	}
	return p.Parser.Parse(ctx, path, src)
}

// slowGo is a Go file a one-millisecond allowance always stops.
func slowGo(extra string) string {
	var b strings.Builder
	b.WriteString("package p\n\n")
	for i := range 5000 {
		fmt.Fprintf(&b, "func Fn%d(x int) int { return x + %d }\n", i, i)
	}
	b.WriteString(extra)
	return b.String()
}

// tooSlowHarness indexes big.go under a one-millisecond allowance: the clock
// stops its first parse.
func tooSlowHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWithOptions(t, map[string]string{"big.go": slowGo("")}, nil,
		Options{Parsers: parse.NewRegistry(parse.WithParseCeiling(time.Millisecond))})
}

// syncUnder runs one refresh with parsers whose ceiling is ceiling (zero: the
// default), and returns its stats and how many times it parsed big.go.
func (h *harness) syncUnder(ceiling time.Duration) (IncrementalStats, int64) {
	h.t.Helper()
	opts := []parse.ParserOption{}
	if ceiling > 0 {
		opts = append(opts, parse.WithParseCeiling(ceiling))
	}
	parsers := &pathParseCounter{Registry: parse.NewRegistry(opts...), path: "big.go"}
	ctx := context.Background()
	changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
	if err != nil {
		h.t.Fatal(err)
	}
	stats, err := Incremental(ctx, h.reg, h.runID, h.walker, changes, IncrementalOptions{Parsers: parsers})
	if err != nil {
		h.t.Fatal(err)
	}
	return stats, parsers.parses.Load()
}

// tooSlowNote is big.go's entry in the run's parse summary, and how many files
// the summary counts as too slow.
func (h *harness) tooSlowNote() (string, int64) {
	h.t.Helper()
	s, err := h.reg.ParseSummary(context.Background(), h.runID)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, n := range s.IncompleteFiles {
		if n.Path == "big.go" {
			return n.Detail, s.TooSlow
		}
	}
	return "", s.TooSlow
}

// TestTooSlowFileIsSkippedAfterThreeClockStops: the index's own parse and two
// refreshes are stopped by the clock on the same content; the fourth read is
// not made. The file keeps what the index holds for it and the parse summary
// says it was skipped as too slow and how to retry.
func TestTooSlowFileIsSkippedAfterThreeClockStops(t *testing.T) {
	h := tooSlowHarness(t)
	for i := 2; i <= registry.ClockStopsBeforeSkip; i++ {
		if stats, n := h.syncUnder(time.Millisecond); n != 1 || stats.Modified != 1 || len(stats.ParseTooSlow) != 0 {
			t.Fatalf("refresh %d: parsed big.go %d times, stats %+v; want it read again", i, n, stats)
		}
		if _, tooSlow := h.tooSlowNote(); tooSlow != 0 && i < registry.ClockStopsBeforeSkip {
			t.Fatalf("after %d clock stops the summary already counts a too-slow file", i)
		}
	}
	files, err := h.reg.Files(t.Context(), h.runID)
	if err != nil {
		t.Fatal(err)
	}
	before := files[0]

	stats, n := h.syncUnder(time.Millisecond)
	if n != 0 || stats.Modified != 0 || !slices.Equal(stats.ParseTooSlow, []string{"big.go"}) {
		t.Fatalf("after %d clock stops: parsed big.go %d times, stats %+v; want it skipped as too slow",
			registry.ClockStopsBeforeSkip, n, stats)
	}
	files, err = h.reg.Files(t.Context(), h.runID)
	if err != nil {
		t.Fatal(err)
	}
	if files[0].Path != "big.go" || files[0].ParseError != before.ParseError || !model.ParseErrorDependsOnRun(files[0].ParseError) {
		t.Errorf("the skipped file's row changed: %+v, was %+v", files[0], before)
	}
	detail, tooSlow := h.tooSlowNote()
	if tooSlow != 1 || !strings.Contains(detail, "skipped: parse too slow") || !strings.Contains(detail, "index --full") {
		t.Errorf("parse summary: too slow %d, big.go %q; want it reported skipped with how to retry", tooSlow, detail)
	}
	// And it stays skipped while nothing changes.
	if _, n := h.syncUnder(time.Millisecond); n != 0 {
		t.Errorf("the next refresh parsed the skipped file %d times", n)
	}
}

// skipped brings h to the state where big.go is skipped as too slow.
func (h *harness) skipped() {
	h.t.Helper()
	for range registry.ClockStopsBeforeSkip - 1 {
		h.syncUnder(time.Millisecond)
	}
	if stats, n := h.syncUnder(time.Millisecond); n != 0 || len(stats.ParseTooSlow) != 1 {
		h.t.Fatalf("precondition: big.go not skipped (parsed %d, %+v)", n, stats)
	}
}

// TestTooSlowFileIsReadOnceItChanges: an edit to a skipped file is parsed, and
// its count starts again from that content.
func TestTooSlowFileIsReadOnceItChanges(t *testing.T) {
	h := tooSlowHarness(t)
	h.skipped()
	h.write("big.go", slowGo("func Extra() {}\n"))
	stats, n := h.syncUnder(time.Millisecond)
	if n != 1 || stats.Modified != 1 || len(stats.ParseTooSlow) != 0 {
		t.Fatalf("edited skipped file: parsed %d times, stats %+v; want it read", n, stats)
	}
	if _, tooSlow := h.tooSlowNote(); tooSlow != 0 {
		t.Errorf("the edited file is still reported too slow")
	}
	// One stop on the new content: the next refresh reads it again.
	if _, n := h.syncUnder(time.Millisecond); n != 1 {
		t.Errorf("one stop on the new content, yet the next refresh parsed it %d times", n)
	}
}

// TestTooSlowFileIsTriedUnderARaisedLimit: a larger allowance than the one the
// stops ran under reads the file again, even when it is stopped once more;
// and a parse the clock does not stop clears the count.
func TestTooSlowFileIsTriedUnderARaisedLimit(t *testing.T) {
	h := tooSlowHarness(t)
	h.skipped()
	stats, n := h.syncUnder(2 * time.Millisecond)
	if n != 1 || len(stats.ParseTooSlow) != 0 {
		t.Fatalf("raised limit: parsed %d times, stats %+v; want it tried", n, stats)
	}
	// The default allowance reads it whole.
	if stats, n := h.syncUnder(0); n != 1 || stats.Modified != 1 {
		t.Fatalf("default limit: parsed %d times, stats %+v", n, stats)
	}
	if _, ok := h.symbolNames()["Fn4999"]; !ok {
		t.Error("the file read under the default allowance lacks its last function")
	}
	stops, err := h.reg.ClockStops(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := stops["big.go"]; ok {
		t.Errorf("a parse the clock did not stop left the count: %+v", stops["big.go"])
	}
}

// TestCleanParseResetsTheClockCount: stops a clean parse interrupts are not
// consecutive. Two stops, then a parse under the default allowance: the count
// is gone, so later stops on the same content start from one.
func TestCleanParseResetsTheClockCount(t *testing.T) {
	h := tooSlowHarness(t)        // stop 1
	h.syncUnder(time.Millisecond) // stop 2
	stops, err := h.reg.ClockStops(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if c := stops["big.go"]; c.Stops != 2 || c.Limit != time.Millisecond {
		t.Fatalf("precondition: %+v, want two stops under 1ms", c)
	}
	if stats, n := h.syncUnder(0); n != 1 || stats.Modified != 1 {
		t.Fatalf("precondition: the default allowance did not parse big.go (%d, %+v)", n, stats)
	}
	if stops, err = h.reg.ClockStops(t.Context()); err != nil {
		t.Fatal(err)
	}
	if c, ok := stops["big.go"]; ok {
		t.Errorf("a clean parse left the count: %+v", c)
	}
}

// TestFullIndexReadsATooSlowFile: a full index (graphlume index --full) reads
// every file, a skipped one included; init --force starts a new index with no
// counts at all.
func TestFullIndexReadsATooSlowFile(t *testing.T) {
	h := tooSlowHarness(t)
	h.skipped()
	ctx := t.Context()
	run, err := h.reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := h.reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	parsers := &pathParseCounter{Registry: parse.NewRegistry(), path: "big.go"}
	sink := NewRegistrySink(w)
	if _, err := NewRunner(h.walker, Options{Parsers: parsers}).Run(ctx, sink); err != nil {
		t.Fatal(err)
	}
	if err := sink.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := h.reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if n := parsers.parses.Load(); n != 1 {
		t.Fatalf("the full index parsed the skipped file %d times, want once", n)
	}
	h.runID = run.ID
	if _, ok := h.symbolNames()["Fn4999"]; !ok {
		t.Error("the full index did not read the skipped file whole")
	}
	if detail, tooSlow := h.tooSlowNote(); tooSlow != 0 || detail != "" {
		t.Errorf("after a clean full index the summary still reports it: %d %q", tooSlow, detail)
	}
}
