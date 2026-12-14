package mcp

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestEditRefusesParseError(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	srv, codeFile := editFixture(t, &countingRefresher{})

	// A body that leaves the function unparseable is refused, nothing written.
	res, _, err := srv.graphlumeEdit(ctx, nil, editArgs{Action: "edit_symbol", Name: "Add", Content: "\treturn a + (b"})
	if err != nil {
		t.Fatalf("edit_symbol: %v", err)
	}
	if res == nil || !res.IsError {
		t.Fatalf("an edit that does not parse was accepted: %s", resultText(res))
	}
	if got, _ := os.ReadFile(codeFile); string(got) != editInitialContent {
		t.Errorf("a refused edit changed the file:\n%s", got)
	}

	// A body that parses is written.
	res, _, err = srv.graphlumeEdit(ctx, nil, editArgs{Action: "edit_symbol", Name: "Add", Content: "\treturn b + a"})
	if err != nil || (res != nil && res.IsError) {
		t.Fatalf("edit_symbol: %v %s", err, resultText(res))
	}
	if got, _ := os.ReadFile(codeFile); !strings.Contains(string(got), "return b + a") {
		t.Errorf("a valid edit was not written:\n%s", got)
	}
}

func TestBatchEditAllOrNothing(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	srv, codeFile := editFixture(t, &countingRefresher{})

	// The second edit does not parse: the first must not be written either.
	res, _, err := srv.graphlumeEdit(ctx, nil, editArgs{Action: "batch_edit", Edits: []batchEditItem{
		{Name: "Add", Content: "\treturn b + a"},
		{Name: "Multiply", Content: "\treturn a * (b"},
	}})
	if err != nil {
		t.Fatalf("batch_edit: %v", err)
	}
	if res == nil || !res.IsError {
		t.Fatalf("a batch with an unparseable edit was accepted: %s", resultText(res))
	}
	if got, _ := os.ReadFile(codeFile); string(got) != editInitialContent {
		t.Errorf("a refused batch changed the file:\n%s", got)
	}

	// A batch of two valid edits in one file is applied together.
	res, _, err = srv.graphlumeEdit(ctx, nil, editArgs{Action: "batch_edit", Edits: []batchEditItem{
		{Name: "Add", Content: "\treturn b + a"},
		{Name: "Multiply", Content: "\treturn b * a"},
	}})
	if err != nil || (res != nil && res.IsError) {
		t.Fatalf("batch_edit: %v %s", err, resultText(res))
	}
	got, _ := os.ReadFile(codeFile)
	if !strings.Contains(string(got), "return b + a") || !strings.Contains(string(got), "return b * a") {
		t.Errorf("batch not fully applied:\n%s", got)
	}

	// An unknown symbol anywhere refuses the whole batch.
	before := string(got)
	res, _, _ = srv.graphlumeEdit(ctx, nil, editArgs{Action: "batch_edit", Edits: []batchEditItem{
		{Name: "Add", Content: "\treturn 1"},
		{Name: "NoSuchSymbol", Content: "\treturn 2"},
	}})
	if res == nil || !res.IsError {
		t.Fatalf("a batch naming a missing symbol was accepted")
	}
	if got, _ := os.ReadFile(codeFile); string(got) != before {
		t.Errorf("a refused batch changed the file:\n%s", got)
	}
}
