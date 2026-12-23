package parse

import (
	"context"
	"fmt"
	"runtime/metrics"
	"strings"
	"testing"
)

// worldStops counts the stop-the-world pauses the runtime has made for
// anything other than garbage collection (runtime.ReadMemStats is one).
func worldStops(t *testing.T) uint64 {
	t.Helper()
	s := []metrics.Sample{{Name: "/sched/pauses/total/other:seconds"}}
	metrics.Read(s)
	if s[0].Value.Kind() != metrics.KindFloat64Histogram {
		t.Fatalf("%s is not available", s[0].Name)
	}
	var n uint64
	for _, c := range s[0].Value.Float64Histogram().Counts {
		n += c
	}
	return n
}

// TestLargeParseDoesNotStopTheWorld: parsing a file of 64 KiB or more stops
// the world once, when the library notes the heap its budget starts from, and
// not again while it parses. gotreesitter's process-heap ceiling polled
// runtime.ReadMemStats, a stop-the-world call, once on entry and then every
// 256 steps of such a parse: 51,045 stops in one 18 s index of
// opentelemetry-go, every one halting every parse worker and the writer.
func TestLargeParseDoesNotStopTheWorld(t *testing.T) {
	var b strings.Builder
	b.WriteString("package big\n\n")
	for i := 0; b.Len() < 256<<10; i++ {
		fmt.Fprintf(&b, "func F%d(a, b int) int {\n\tif a > b {\n\t\treturn a - b + %d\n\t}\n\treturn b - a\n}\n\n", i, i)
	}
	p := NewRegistry().ForLanguage("go")
	if p == nil {
		t.Fatal("no Go parser")
	}
	before := worldStops(t)
	res, err := p.Parse(context.Background(), "big.go", []byte(b.String()))
	stops := worldStops(t) - before
	if err != nil || res == nil {
		t.Fatalf("parse: %v", err)
	}
	if stops > 1 {
		t.Errorf("parsing %d KiB stopped the world %d times; want at most one", b.Len()>>10, stops)
	}
}
