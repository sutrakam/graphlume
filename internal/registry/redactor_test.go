package registry

import (
	"context"
	"errors"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// setRedactorForTest installs f as the symbol-text redactor and returns a
// function that puts the previous one back.
func setRedactorForTest(f SymbolTextRedactor) func() {
	prev := symbolTextRedactor
	symbolTextRedactor = f
	return func() { symbolTextRedactor = prev }
}

// writeOneSymbolForTest stores one function whose signature is sig through
// the full-build writer and returns the first error any step reported.
func writeOneSymbolForTest(t *testing.T, sig string) error {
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
	defer func() { _ = w.Close() }()
	f := model.File{Path: "a.go", Language: "go", ContentHash: "h1", ParseStatus: "ok"}
	fid, err := w.AddFile(ctx, &f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: "F", FQN: "a.F",
		Signature: sig, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}); err != nil {
		return err
	}
	return w.Flush(ctx)
}

// TestSymbolWriteFailsWithoutRedactor: with no redactor installed, a write
// of symbol text is refused rather than stored unredacted or silently
// blanked (X9).
func TestSymbolWriteFailsWithoutRedactor(t *testing.T) {
	restore := setRedactorForTest(nil)
	defer restore()
	err := writeOneSymbolForTest(t, "func F(key string)")
	if !errors.Is(err, ErrNoRedactor) {
		t.Fatalf("want ErrNoRedactor, got %v", err)
	}
}

// TestReplaceFileFailsWithoutRedactor: the incremental write path refuses
// symbol text too.
func TestReplaceFileFailsWithoutRedactor(t *testing.T) {
	restore := setRedactorForTest(nil)
	defer restore()
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	f := model.File{Path: "b.go", Language: "go", ContentHash: "h2", ParseStatus: "ok"}
	syms := []model.Symbol{{Kind: model.KindFunction, Name: "G", FQN: "b.G", Doc: "G does it.",
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}}
	err = r.ReplaceFile(ctx, run.ID, &f, syms, nil, AllowCommittedRun())
	if !errors.Is(err, ErrNoRedactor) {
		t.Fatalf("want ErrNoRedactor, got %v", err)
	}
}

// TestSymbolWithoutTextNeedsNoRedactor: a symbol with neither signature nor
// doc carries no text to redact and is stored as before.
func TestSymbolWithoutTextNeedsNoRedactor(t *testing.T) {
	restore := setRedactorForTest(nil)
	defer restore()
	if err := writeOneSymbolForTest(t, ""); err != nil {
		t.Fatalf("symbol without text: %v", err)
	}
}
