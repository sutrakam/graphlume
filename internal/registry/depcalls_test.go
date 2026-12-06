package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// seedUnboundCalls is svc/pay.go with charge (lines 5-9, two unbound calls),
// refund (12-15, one) and a call outside both at line 20.
func seedUnboundCalls(t *testing.T) (*Registry, int64) {
	t.Helper()
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	f := model.File{Path: "svc/pay.go", Language: "go", ContentHash: "p1", ParseStatus: "ok"}
	fid, err := w.AddFile(ctx, &f)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []struct {
		name       string
		start, end int
	}{{"charge", 5, 9}, {"refund", 12, 15}} {
		s := model.Symbol{FileID: fid, Kind: model.KindFunction, Name: d.name, FQN: "svc." + d.name,
			Range:      model.Range{Start: model.Position{Line: d.start}, End: model.Position{Line: d.end}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		if _, err := w.AddSymbol(ctx, &s); err != nil {
			t.Fatal(err)
		}
	}
	_ = w.Flush(ctx)
	_ = w.Close()
	if err := r.ReplaceFileReferences(ctx, run.ID, fid, []Reference{
		{Name: "New", Kind: "reference.call", Receiver: "stripe", ReceiverKind: "name", Line: 6, Col: 6},
		{Name: "Capture", Kind: "reference.call", Receiver: "stripe.Charge", ReceiverKind: "type", Line: 8, Col: 1},
		{Name: "Refund", Kind: "reference.call", Receiver: "stripe", ReceiverKind: "name", Line: 13, Col: 2},
		{Name: "Println", Kind: "reference.call", Receiver: "fmt", ReceiverKind: "name", Line: 20, Col: 1},
	}, []Import{{Path: "example.com/stripe", Line: 3}}); err != nil {
		t.Fatal(err)
	}
	return r, run.ID
}

func callNames(cs []UnboundCall) string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Name)
	}
	return strings.Join(out, ",")
}

// TestUnboundCallsInDefinitionsReadsEachDefinitionOfAFile: one call for several
// definitions of one file, each bounded by its own end line and limit.
func TestUnboundCallsInDefinitionsReadsEachDefinitionOfAFile(t *testing.T) {
	r, runID := seedUnboundCalls(t)
	calls, truncated, err := r.UnboundCallsInDefinitions(context.Background(), runID, "svc/pay.go", []int{5, 12, 0}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := callNames(calls[5]); got != "New" || !truncated[5] {
		t.Errorf("charge, limit 1: got %q truncated=%v, want New truncated=true", got, truncated[5])
	}
	if got := callNames(calls[12]); got != "Refund" || truncated[12] {
		t.Errorf("refund: got %q truncated=%v, want Refund truncated=false", got, truncated[12])
	}
	if got := callNames(calls[0]); got != "New" || !truncated[0] {
		t.Errorf("line 0 reads the whole file: got %q truncated=%v", got, truncated[0])
	}
	one, _, err := r.UnboundCallsInDefinition(context.Background(), runID, "svc/pay.go", 5, 10)
	if err != nil || callNames(one) != "New,Capture" {
		t.Errorf("the single-definition form: got %q, %v", callNames(one), err)
	}
}

// TestUnboundCallReadsStartFromTheFile: audit B-1. Joined from the symbol side,
// the end-line read planned as idx_symbols_name (index_run_id=?) and walked
// every symbol of the run: 0.38 s a call on the private corpus, once per pack item.
func TestUnboundCallReadsStartFromTheFile(t *testing.T) {
	ends := explain(t, definitionEndsSQL, 1, "svc/pay.go", 1)
	if !strings.Contains(ends, "idx_symbols_file (file_id=?)") || strings.Contains(ends, "idx_symbols_name") {
		t.Errorf("the definition range is not read by file id:\n%s", ends)
	}
	calls := explain(t, unboundCallsSQL, 1, "svc/pay.go", 1, 5, 9, 201)
	if !strings.Contains(calls, "idx_refs_file_line (file_id=? AND start_line>? AND start_line<?)") {
		t.Errorf("the calls are not read by file id and line:\n%s", calls)
	}
	for _, plan := range []string{ends, calls} {
		if !strings.Contains(plan, "sqlite_autoindex_files_1 (index_run_id=? AND path=?)") {
			t.Errorf("the read does not start from the file:\n%s", plan)
		}
	}
}
