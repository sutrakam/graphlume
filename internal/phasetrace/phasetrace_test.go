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
