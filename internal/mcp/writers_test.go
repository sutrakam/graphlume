package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

func seedWriters(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	f := model.File{Path: "svc/state.go", Language: "go", ContentHash: "c1", ParseStatus: "ok", SizeBytes: 900}
	fid, _ := w.AddFile(ctx, &f)
	sym := func(kind model.EntityKind, name string, line int) int64 {
		s := model.Symbol{FileID: fid, Kind: kind, Name: name, FQN: "svc." + name,
			Range:      model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 3}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		id, _ := w.AddSymbol(ctx, &s)
		return id
	}
	field := sym(model.KindField, "balance", 3)
	setter := sym(model.KindFunction, "Deposit", 10)
	reader := sym(model.KindFunction, "Show", 20)
	_ = w.Flush(ctx)
	_ = w.Close()
	edge := func(src int64, kind model.EdgeKind, line int) model.Edge {
		return model.Edge{SrcID: src, DstID: field, Kind: kind, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: f.Path, Range: model.Range{Start: model.Position{Line: line}},
				Source: model.SourceSourceCode, Detail: "assignment target"}}
	}
	_, _ = reg.AddResolvedEdges(ctx, runID, []model.Edge{
		edge(setter, model.EdgeWrites, 12), edge(reader, model.EdgeReferences, 22)})
}

// TestWritersListsOnlyTheWriteSites: the writers action answers "who writes
// this field" from WRITES edges and does not list plain references.
func TestWritersListsOnlyTheWriteSites(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedWriters, withProfile(config.MCPCompact))
	text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "writers", "name": "balance"}))
	if !strings.Contains(text, "Deposit") {
		t.Errorf("the writer is missing:\n%s", text)
	}
	if strings.Contains(text, "Show") {
		t.Errorf("a reader is listed as a writer:\n%s", text)
	}
	if strings.Contains(text, "Unknown action") {
		t.Fatalf("writers is not routed:\n%s", text)
	}
}

// unrecordedWrite is a Python attribute written in one function through a
// receiver no pass could type, and read in another.
func unrecordedWrite(b *indexBuilder) {
	b.fileText("svc/state.py", "python", strings.Join([]string{
		"class Account:",
		"    balance = 0",
		"def deposit(acc):",
		"    acc.balance = 5",
		"def show(acc):",
		"    return acc.balance == 5",
		"",
	}, "\n"),
		typ("Account", model.KindClass, 1, 2), typ("balance", model.KindField, 2, 2), fn("deposit", 3, 4), fn("show", 5, 6))
	b.wellBound("python", ".py")
}

// TestWritersNamesAnAssignmentNothingRecorded: no writer in the graph is not
// "nobody writes it" while the text assigns the name; a read is not named.
func TestWritersNamesAnAssignmentNothingRecorded(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, unrecordedWrite, withProfile(config.MCPCompact))
	text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "writers", "name": "balance"}))
	if first := firstLine(text); !strings.HasPrefix(first, leadIncomplete+" — ") {
		t.Errorf("an unrecorded assignment leaves the first line sure: %q", first)
	}
	if !strings.Contains(text, "svc/state.py:4") {
		t.Errorf("the assignment is not named:\n%s", text)
	}
	if strings.Contains(text, "svc/state.py:6") {
		t.Errorf("a comparison is named as an assignment:\n%s", text)
	}
}

// TestWritersOfAFieldOnlyReadStaysClean: the text check finds nothing to add
// where the other uses are reads.
func TestWritersOfAFieldOnlyReadStaysClean(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, func(b *indexBuilder) {
		b.fileText("svc/state.go", "go", strings.Join([]string{
			"package svc",
			"type Account struct {",
			"\tbalance int",
			"}",
			"func Show(a Account) bool {",
			"\treturn a.balance == 5",
			"}",
			"",
		}, "\n"),
			typ("Account", model.KindClass, 2, 4), typ("balance", model.KindField, 3, 3), fn("Show", 5, 7))
		b.wellBound("go", ".go")
	}, withProfile(config.MCPCompact))
	text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "writers", "name": "balance"}))
	if strings.Contains(text, "svc/state.go:6") {
		t.Errorf("a read is named as an assignment:\n%s", text)
	}
}

// callersInTestsFirst has two callers in tests, whose path sorts first, two in
// production code, and one low-confidence guess in production code.
func callersInTestsFirst(b *indexBuilder) {
	b.file("a/pay_test.go", "go", 40, fn("TestPay", 1, 5), fn("TestPayTwice", 7, 12))
	b.file("b/pay.go", "go", 40, fn("Pay", 1, 3), fn("Checkout", 5, 9), fn("Refund", 11, 15), fn("Guess", 17, 20))
	pay := symKey("b/pay.go", "Pay", 1)
	b.call(symKey("a/pay_test.go", "TestPay", 1), pay, "Pay", "", "a/pay_test.go", 3, model.ConfidenceExact)
	b.call(symKey("a/pay_test.go", "TestPayTwice", 7), pay, "Pay", "", "a/pay_test.go", 9, model.ConfidenceExact)
	b.call(symKey("b/pay.go", "Checkout", 5), pay, "Pay", "", "b/pay.go", 6, model.ConfidenceHigh)
	b.call(symKey("b/pay.go", "Refund", 11), pay, "Pay", "", "b/pay.go", 12, model.ConfidenceMedium)
	b.call(symKey("b/pay.go", "Guess", 17), pay, "Pay", "", "b/pay.go", 18, model.ConfidenceLow)
	b.wellBound("go", ".go")
}

// TestCallersListsProductionCodeBeforeTests: a page cut short keeps the callers
// a change breaks. A low-confidence row stays behind every other, and reading
// on in pages gives each row once.
func TestCallersListsProductionCodeBeforeTests(t *testing.T) {
	parallelTest(t)
	fs := serverFor(t, callersInTestsFirst)
	want := []string{"Checkout", "Refund", "TestPay", "TestPayTwice", "Guess"}
	for _, limit := range []int{5, 2, 1} {
		var got []string
		for offset := 0; offset < len(want); offset += limit {
			_, res := answer(t, fs.sess, "callers", map[string]any{"name": "Pay", "limit": limit, "offset": offset, "min_confidence": "low"})
			for _, it := range wireResponse(t, res).Items {
				got = append(got, it.Name)
			}
		}
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("limit %d: rows %v, want %v", limit, got, want)
		}
	}
}
