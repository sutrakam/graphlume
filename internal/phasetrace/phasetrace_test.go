package phasetrace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestATraceIsValidChromeJSONWithLanes(t *testing.T) {
	Enable("") // no command span: this test counts the phases it opens
	t.Cleanup(Disable)
	endAll := Begin("resolve", "resolve")
	a := BeginParallel("indexer", "scip-python on a", "project", "a")
	b := BeginParallel("indexer", "scip-typescript on b")
	time.Sleep(2 * time.Millisecond)
	a()
	b()
	endAll()
	p := filepath.Join(t.TempDir(), "t.json")
	if err := Write(p); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		TraceEvents []event `json:"traceEvents"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if len(doc.TraceEvents) != 3 {
		t.Fatalf("%d events, want 3", len(doc.TraceEvents))
	}
	tids := map[int]bool{}
	var outer event
	for _, e := range doc.TraceEvents {
		if e.Ph != "X" || e.Dur <= 0 {
			t.Errorf("event %+v: want a complete event with a duration", e)
		}
		tids[e.TID] = true
		if e.Name == "resolve" {
			outer = e
		}
	}
	if len(tids) != 3 {
		t.Errorf("parallel phases share a lane: tids %v", tids)
	}
	for _, e := range doc.TraceEvents {
		if e.TS < outer.TS || e.TS+e.Dur > outer.TS+outer.Dur {
			t.Errorf("%s is not inside the resolve phase", e.Name)
		}
	}
}

func TestOffRecordsNothing(t *testing.T) {
	on.Store(false)
	mu.Lock()
	events = nil
	mu.Unlock()
	Begin("x", "y")()
	if len(events) != 0 {
		t.Error("recorded while off")
	}
}

// TestNestedPhasesStayNestedAfterRounding reproduces the audit's flake with
// exact instants: resolve runs 900 ns to 10 500 ns, a and b 1 000 ns to
// 10 400 ns. Truncating start and duration separately put a's end (1 + 9 us)
// past resolve's (0 + 9 us).
func TestNestedPhasesStayNestedAfterRounding(t *testing.T) {
	// The clock is read by Enable, the three begins, then the three ends.
	ticks := []int64{0, 900, 1_000, 1_000, 10_400, 10_400, 10_500}
	i := 0
	prev := now
	now = func() time.Time {
		v := ticks[i]
		if i < len(ticks)-1 {
			i++
		}
		return time.Unix(0, v)
	}
	t.Cleanup(func() { now = prev })
	Enable("")
	t.Cleanup(Disable)
	endAll := Begin("resolve", "resolve")
	a := BeginParallel("indexer", "a")
	b := BeginParallel("indexer", "b")
	a()
	b()
	endAll()
	p := filepath.Join(t.TempDir(), "t.json")
	if err := Write(p); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		TraceEvents []event `json:"traceEvents"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var outer event
	for _, e := range doc.TraceEvents {
		if e.Name == "resolve" {
			outer = e
		}
	}
	for _, e := range doc.TraceEvents {
		if e.TS < outer.TS || e.TS+e.Dur > outer.TS+outer.Dur {
			t.Errorf("%s [%d, %d] is not inside resolve [%d, %d]", e.Name, e.TS, e.TS+e.Dur, outer.TS, outer.TS+outer.Dur)
		}
	}
}
