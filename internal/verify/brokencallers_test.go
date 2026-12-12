package verify

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// BrokenCallers is check A for one file read by its caller: the callers it
// reports are check A's, at the floor asked for, with the callee and why.
func TestBrokenCallersForOneFile(t *testing.T) {
	before := SourceFacts{Parsed: true, Definitions: []Definition{
		fn("Save", 1, "func Save(id string) error", "a"),
		fn("Load", 1, "func Load(id string) error", "a"),
		fn("Drop", 0, "func Drop()", "a"),
	}}
	after := SourceFacts{Parsed: true, Definitions: []Definition{
		fn("Save", 2, "func Save(id string, n int) error", "b"),
		fn("Load", 1, "func Load(id string) error", "changed body"),
	}}
	g := fakeGraph{callers: map[string]CallerSet{
		"store.go#Save": {Found: true, Callers: []Caller{
			{Name: "Place", Path: "service.go", Line: 3, Confidence: model.ConfidenceExact},
			{Name: "Retry", Path: "retry.go", Line: 9, Confidence: model.ConfidenceMedium},
			{Name: "Same", Path: "store.go", Line: 12, Confidence: model.ConfidenceExact},
		}},
		"store.go#Load": {Found: true, Callers: []Caller{{Name: "Read", Path: "read.go", Line: 2, Confidence: model.ConfidenceExact}}},
		"store.go#Drop": {Found: true, Callers: []Caller{{Name: "Clean", Path: "clean.go", Line: 7, Confidence: model.ConfidenceHigh}}},
	}}
	got, err := BrokenCallers(context.Background(), "store.go", before, after, g, model.ConfidenceHigh)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("broken callers = %+v, want Place of Save and Clean of Drop", got)
	}
	if b := got[0]; b.Callee != "Save" || b.Removed || b.Reason != "parameter count changed from 1 to 2" ||
		b.Caller.Path != "service.go" || b.Caller.Line != 3 || b.Caller.Confidence != model.ConfidenceExact {
		t.Errorf("first = %+v", b)
	}
	if b := got[1]; b.Callee != "Drop" || !b.Removed || b.Caller.Path != "clean.go" || b.Caller.Line != 7 {
		t.Errorf("second = %+v", b)
	}

	// An after side the parser could not read concludes nothing.
	got, err = BrokenCallers(context.Background(), "store.go", before, SourceFacts{}, g, model.ConfidenceHigh)
	if err != nil || len(got) != 0 {
		t.Errorf("unparsed after side: %+v %v", got, err)
	}
}
