package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func seedSigned(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	f := model.File{Path: "svc/pay.go", Language: "go", ContentHash: "p1", ParseStatus: "ok", SizeBytes: 80}
	fid, _ := w.AddFile(ctx, &f)
	s := model.Symbol{FileID: fid, Kind: model.KindFunction, Name: "Charge", FQN: "svc.Charge",
		Range:      model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 5}},
		Signature:  "func Charge(ctx context.Context, cents int64) error",
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
	_, _ = w.AddSymbol(ctx, &s)
	_ = w.Flush(ctx)
	_ = w.Close()
}

// The signature is repository text, so it must arrive under SOURCE EVIDENCE
// (untrusted), never in the INFERRED rows (audit W-8).
func TestSymbolToolShowsTheSignatureAsEvidence(t *testing.T) {
	fs := newFullServer(t, seedSigned)
	text, res := answer(t, fs.sess, "symbol", map[string]any{"name": "Charge"})
	if res.IsError {
		t.Fatal(text)
	}
	ev := strings.Index(text, "=== SOURCE EVIDENCE ===")
	sig := strings.Index(text, "func Charge(ctx context.Context, cents int64) error")
	if ev < 0 || sig < ev {
		t.Fatalf("the signature is missing or outside SOURCE EVIDENCE:\n%s", text)
	}
}
