package parse

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

type fakeFallback struct {
	lang  string
	facts *Facts
	err   error
	calls int
}

func (f *fakeFallback) Name() string           { return "fake" }
func (f *fakeFallback) Supports(l string) bool { return l == f.lang }
func (f *fakeFallback) Languages() []string    { return []string{f.lang} }
func (f *fakeFallback) Symbols(context.Context, string, []byte) ([]TaggedSymbol, error) {
	return nil, nil
}
func (f *fakeFallback) Facts(context.Context, string, []byte) (*Facts, error) {
	f.calls++
	return f.facts, f.err
}

func withFallback(t *testing.T, b Backend) {
	t.Helper()
	old := fallbackBackend
	fallbackBackend = func() Backend { return b }
	t.Cleanup(func() { fallbackBackend = old })
}

func deepErlang() []byte {
	d := 4 * maxQueryDepth
	return []byte("-module(deep).\nf() -> " + strings.Repeat("f(", d) + strings.Repeat(")", d) + ".\n")
}

func TestBudgetExceededFileIsReadByTheFallback(t *testing.T) {
	if raceEnabled {
		t.Skip("wall-clock sensitive, as TestAnAbsurdlyNestedFileIsRecordedAsPartialQuickly")
	}
	fb := &fakeFallback{lang: "erlang", facts: &Facts{
		Symbols:    []TaggedSymbol{{Name: "f", Kind: model.KindFunction, Range: model.Range{Start: model.Position{Line: 2}}}},
		References: []Reference{{Name: "f", Kind: "reference.call", Range: model.Range{Start: model.Position{Line: 2}}}},
		Imports:    []Import{{Path: "-import(lists, [map/2])."}}, // as the Erlang query captures it; fixImports reads the module
	}}
	withFallback(t, fb)
	res, err := NewRegistry().ForLanguage("erlang").Parse(context.Background(), "deep.erl", deepErlang())
	if err != nil {
		t.Fatal(err)
	}
	if fb.calls != 1 || res.Status != StatusPartial || res.Reason != model.ParseReasonBudgetExceeded {
		t.Fatalf("calls=%d status=%s reason=%s", fb.calls, res.Status, res.Reason)
	}
	if res.RecoveredByBackend != 1 || len(res.Symbols) != 1 || res.Symbols[0].Confidence != model.ConfidenceMedium {
		t.Errorf("symbols = %+v recovered=%d", res.Symbols, res.RecoveredByBackend)
	}
	if len(res.References) != 1 || res.References[0].Receiver != model.OpaqueReceiver || res.References[0].ReceiverKind != model.ReceiverExpr {
		t.Errorf("references = %+v, want one with an opaque receiver", res.References)
	}
	if len(res.Imports) != 1 || res.Imports[0].Path != "lists" {
		t.Errorf("imports = %+v", res.Imports)
	}
	if res.Err == nil || !strings.Contains(res.Err.Error(), "nests more than") || !strings.Contains(res.Err.Error(), "read by the C tree-sitter runtime instead: 1 definitions") {
		t.Errorf("note = %v", res.Err)
	}
}

func TestAFailingFallbackKeepsTheOriginalResult(t *testing.T) {
	if raceEnabled {
		t.Skip("wall-clock sensitive")
	}
	withFallback(t, &fakeFallback{lang: "erlang", err: errors.New("boom")})
	res, err := NewRegistry().ForLanguage("erlang").Parse(context.Background(), "deep.erl", deepErlang())
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusPartial || len(res.Symbols) != 0 || res.RecoveredByBackend != 0 {
		t.Errorf("status=%s symbols=%d recovered=%d", res.Status, len(res.Symbols), res.RecoveredByBackend)
	}
	if res.Err == nil || !strings.Contains(res.Err.Error(), "could not read it either: boom") {
		t.Errorf("note = %v", res.Err)
	}
}

func TestCleanParseNeverConsultsTheFallback(t *testing.T) {
	fb := &fakeFallback{lang: "go", facts: &Facts{}}
	withFallback(t, fb)
	res, err := NewRegistry().ForLanguage("go").Parse(context.Background(), "a.go", []byte("package p\n\nfunc A() {}\n"))
	if err != nil || res.Status != StatusOK || fb.calls != 0 {
		t.Fatalf("err=%v status=%s calls=%d", err, res.Status, fb.calls)
	}
}

func TestSyntaxErrorsDoNotTriggerTheFallback(t *testing.T) {
	fb := &fakeFallback{lang: "go", facts: &Facts{}}
	withFallback(t, fb)
	res, err := NewRegistry().ForLanguage("go").Parse(context.Background(), "a.go", []byte("package p\n\nfunc A() {\n\tx := \n}\n\nfunc B() {}\n"))
	if err != nil || res.Reason != model.ParseReasonSyntaxErrors || fb.calls != 0 {
		t.Fatalf("err=%v reason=%s calls=%d", err, res.Reason, fb.calls)
	}
}

func TestNotebooksNeverGoToTheFallback(t *testing.T) {
	fb := &fakeFallback{lang: "python", facts: &Facts{}}
	withFallback(t, fb)
	res := &Result{Language: "python", Status: StatusFailed, Err: errors.New("x")}
	if got := withBackendFallback(context.Background(), res, "a.ipynb", []byte("{}"), time.Second); fb.calls != 0 || got.Status != StatusFailed {
		t.Fatalf("calls=%d status=%s", fb.calls, got.Status)
	}
}

func TestDefaultBuildHasNoFallback(t *testing.T) {
	if ActiveBackendName == "purego" && fallbackBackend() != nil {
		t.Fatal("the pure-Go build has a fallback runtime")
	}
}
