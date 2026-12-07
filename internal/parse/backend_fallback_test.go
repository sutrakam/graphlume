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
	got   []byte
	// during, when set, runs inside Facts (a test cancels its context there).
	during func()
}

func (f *fakeFallback) Name() string           { return "fake" }
func (f *fakeFallback) Supports(l string) bool { return l == f.lang }
func (f *fakeFallback) Languages() []string    { return []string{f.lang} }
func (f *fakeFallback) Symbols(context.Context, string, []byte) ([]TaggedSymbol, error) {
	return nil, nil
}
func (f *fakeFallback) Facts(_ context.Context, _ string, src []byte) (*Facts, error) {
	f.calls++
	f.got = src
	if f.during != nil {
		f.during()
	}
	return f.facts, f.err
}

// sizedFallback is a fakeFallback that also takes the size limit.
type sizedFallback struct {
	fakeFallback
	maxBytes int
}

func (f *sizedFallback) factsWithin(ctx context.Context, lang string, src []byte, maxBytes int) (*Facts, error) {
	f.maxBytes = maxBytes
	return f.Facts(ctx, lang, src)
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
	if got, _ := withBackendFallback(context.Background(), res, "a.ipynb", []byte("{}"), time.Second, DefaultMaxSourceBytes); fb.calls != 0 || got.Status != StatusFailed {
		t.Fatalf("calls=%d status=%s", fb.calls, got.Status)
	}
}

func TestDefaultBuildHasNoFallback(t *testing.T) {
	if ActiveBackendName == "purego" && fallbackBackend() != nil {
		t.Fatal("the pure-Go build has a fallback runtime")
	}
}

func goSyms(names ...string) []TaggedSymbol {
	out := make([]TaggedSymbol, 0, len(names))
	for i, n := range names {
		out = append(out, TaggedSymbol{Name: n, Kind: model.KindFunction, Range: model.Range{Start: model.Position{Line: i + 1}}})
	}
	return out
}

func failedGo() *Result {
	return &Result{Language: "go", Status: StatusFailed, Err: errors.New("the pure-Go runtime failed")}
}

func TestAFailedFileIsReadByTheFallback(t *testing.T) {
	withFallback(t, &fakeFallback{lang: "go", facts: &Facts{Symbols: goSyms("A")}})
	res, _ := withBackendFallback(context.Background(), failedGo(), "a.go", []byte("package p\n"), time.Second, DefaultMaxSourceBytes)
	if res.Status != StatusPartial || res.RecoveredByBackend != 1 || len(res.Symbols) != 1 {
		t.Fatalf("status=%s recovered=%d symbols=%+v", res.Status, res.RecoveredByBackend, res.Symbols)
	}
}

// A classic-Mac file reaches the C runtime with its lone CRs read as line
// feeds, as the pure-Go runtime read it, so the two agree on line numbers.
func TestTheFallbackReadsALoneCRFileAsLines(t *testing.T) {
	fb := &fakeFallback{lang: "go", facts: &Facts{}}
	withFallback(t, fb)
	src := []byte("package p\r\rfunc A() {}\r\n")
	if _, err := withBackendFallback(context.Background(), failedGo(), "a.go", src, time.Second, DefaultMaxSourceBytes); err != nil {
		t.Fatal(err)
	}
	if string(fb.got) != "package p\n\nfunc A() {}\r\n" {
		t.Fatalf("the C runtime was given %q", fb.got)
	}
	if string(src) != "package p\r\rfunc A() {}\r\n" {
		t.Fatalf("the caller's source was changed: %q", src)
	}
}

func TestAFallbackThatReadsLessKeepsTheResult(t *testing.T) {
	withFallback(t, &fakeFallback{lang: "go", facts: &Facts{Symbols: goSyms("A")}})
	in := failedGo()
	in.Symbols = []model.Symbol{{Name: "A"}, {Name: "B"}}
	res, _ := withBackendFallback(context.Background(), in, "a.go", []byte("package p\n"), time.Second, DefaultMaxSourceBytes)
	if len(res.Symbols) != 2 || res.RecoveredByBackend != 0 || res.Status != StatusFailed {
		t.Fatalf("status=%s recovered=%d symbols=%+v", res.Status, res.RecoveredByBackend, res.Symbols)
	}
}

func TestAFallbackWithNoResultSaysSo(t *testing.T) {
	withFallback(t, &fakeFallback{lang: "go"})
	res, _ := withBackendFallback(context.Background(), failedGo(), "a.go", []byte("package p\n"), time.Second, DefaultMaxSourceBytes)
	if res.Status != StatusFailed || res.Err == nil || !strings.Contains(res.Err.Error(), "could not read it either: no result") {
		t.Fatalf("status=%s note=%v", res.Status, res.Err)
	}
}

// Definitions recovered by line shape are discarded when the C runtime's
// reading is adopted, and so are their count and their note.
func TestAnAdoptedFallbackDropsTheShapeRecovery(t *testing.T) {
	withFallback(t, &fakeFallback{lang: "go", facts: &Facts{Symbols: goSyms("A", "B", "C")}})
	in := failedGo()
	in.Symbols = []model.Symbol{{Name: "A"}, {Name: "B"}}
	in.RecoveredByShape = 2
	in.Err = errors.New("the pure-Go runtime failed" + recoveredNote(2))
	res, _ := withBackendFallback(context.Background(), in, "a.go", []byte("package p\n"), time.Second, DefaultMaxSourceBytes)
	if res.RecoveredByShape != 0 || res.RecoveredByBackend != 3 {
		t.Fatalf("shape=%d backend=%d", res.RecoveredByShape, res.RecoveredByBackend)
	}
	if msg := res.Err.Error(); strings.Contains(msg, "recovered by line shape") || !strings.HasPrefix(msg, "the pure-Go runtime failed") || !strings.Contains(msg, "read by the C tree-sitter runtime instead: 3 definitions") {
		t.Fatalf("note = %q", msg)
	}
}

// A cancelled run is not a fact about the file: the fallback is not consulted
// and the cancellation comes back as the error.
func TestACancelledRunSkipsTheFallback(t *testing.T) {
	fb := &fakeFallback{lang: "go", facts: &Facts{Symbols: goSyms("A")}}
	withFallback(t, fb)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := withBackendFallback(ctx, failedGo(), "a.go", []byte("package p\n"), time.Second, DefaultMaxSourceBytes)
	if !errors.Is(err, context.Canceled) || res != nil || fb.calls != 0 {
		t.Fatalf("res=%v err=%v calls=%d, want no result, context.Canceled and no call", res, err, fb.calls)
	}
}

// A run cancelled while the C runtime reads the file returns the cancellation,
// not a note that the C runtime could not read it.
func TestACancellationDuringTheFallbackIsReturned(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fb := &fakeFallback{lang: "go", err: context.Canceled, during: cancel}
	withFallback(t, fb)
	res, err := withBackendFallback(ctx, failedGo(), "a.go", []byte("package p\n"), time.Second, DefaultMaxSourceBytes)
	if !errors.Is(err, context.Canceled) || res != nil {
		t.Fatalf("res=%v err=%v, want no result and context.Canceled", res, err)
	}
}

// The C runtime is given the registry's configured size limit, not the default.
func TestTheFallbackGetsTheConfiguredSizeLimit(t *testing.T) {
	fb := &sizedFallback{fakeFallback: fakeFallback{lang: "erlang", facts: &Facts{}}}
	withFallback(t, fb)
	if _, err := withBackendFallback(context.Background(), &Result{Language: "erlang", Status: StatusFailed, Err: errors.New("x")},
		"a.erl", []byte("-module(a).\n"), time.Second, 8<<20); err != nil {
		t.Fatal(err)
	}
	if fb.calls != 1 || fb.maxBytes != 8<<20 {
		t.Fatalf("calls=%d maxBytes=%d, want 1 call with %d", fb.calls, fb.maxBytes, 8<<20)
	}
}
