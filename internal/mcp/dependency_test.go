package mcp

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	devctx "github.com/sutrakam/graphlume/internal/context"
	"github.com/sutrakam/graphlume/internal/deps"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

const stripeDep = `package stripe

import "context"

// Charge is one payment.
type Charge struct{ ID string }

// Capture captures an authorised charge.
func (c *Charge) Capture(ctx context.Context, amount int64) (*Charge, error) { return c, nil }

// New makes a client.
func New(key string) *Charge { return &Charge{} }
`

// depsRepo is a repository root pinning example.com/stripe v1.2.0, with a
// deps.db holding that package. It returns the root and deps.db's path.
func depsRepo(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"),
		[]byte("module example.com/shop\n\ngo 1.21\n\nrequire example.com/stripe v1.2.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "stripe")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "charge.go"), []byte(stripeDep), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st, err := deps.Open(ctx, deps.Path(root))
	if err != nil {
		t.Fatal(err)
	}
	sel := deps.Selection{Candidates: []deps.Candidate{{Ecosystem: deps.EcosystemGo, ImportPath: "example.com/stripe",
		Module: "example.com/stripe", Version: "v1.2.0", Dir: src}}}
	if _, err := st.Fill(ctx, sel, deps.FillOptions{MaxBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return root, deps.Path(root)
}

func digest(t *testing.T, path string) [32]byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(b)
}

// seedStripeCaller is a Go file whose chargeCustomer calls stripe.New and,
// on a value of the stated type stripe.Charge, Capture.
func seedStripeCaller(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	f := model.File{Path: "svc/pay.go", Language: "go", ContentHash: "p1", ParseStatus: "ok", SizeBytes: 300}
	fid, _ := w.AddFile(ctx, &f)
	s := model.Symbol{FileID: fid, Kind: model.KindFunction, Name: "chargeCustomer", FQN: "svc.chargeCustomer",
		Range:      model.Range{Start: model.Position{Line: 5}, End: model.Position{Line: 9}},
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
	_, _ = w.AddSymbol(ctx, &s)
	_ = w.IndexFileText(ctx, fid, f.Path, "package svc\n\nimport \"example.com/stripe\"\n\nfunc chargeCustomer() {\n"+
		"\tc := stripe.New(\"k\")\n\tvar ch *stripe.Charge = c\n\tch.Capture(nil, 1)\n}\n")
	_ = w.Flush(ctx)
	_ = w.Close()
	if err := reg.ReplaceFileReferences(ctx, runID, fid, []registry.Reference{
		{Name: "New", Kind: "reference.call", Receiver: "stripe", ReceiverKind: "name", Line: 6, Col: 6},
		{Name: "Capture", Kind: "reference.call", Receiver: "stripe.Charge", ReceiverKind: "type", Line: 8, Col: 1},
		{Name: "Println", Kind: "reference.call", Receiver: "fmt", ReceiverKind: "name", Line: 20, Col: 1},
	}, []registry.Import{{Path: "example.com/stripe", Line: 3}}); err != nil {
		panic(err)
	}
}

// TestDependencyToolAnswersFromThePinnedSource: the dependency tool serves
// a stored signature as high-confidence evidence, says when the pinned
// version declares no such name, and for a package deps.db has not filled
// answers INCOMPLETE without writing anything.
func TestDependencyToolAnswersFromThePinnedSource(t *testing.T) {
	parallelTest(t)
	root, db := depsRepo(t)
	fs := newFullServer(t, seedStripeCaller, withRepoRoot(root))
	before := digest(t, db)

	text, res := answer(t, fs.sess, "dependency", map[string]any{"package": "example.com/stripe", "symbol": "Charge.Capture"})
	if res.IsError || !strings.Contains(text, "1 declaration(s) for Charge.Capture in example.com/stripe, read from example.com/stripe v1.2.0") ||
		!strings.Contains(text, "func (c *Charge) Capture(ctx context.Context, amount int64) (*Charge, error)") ||
		!strings.Contains(text, "confidence=high") || strings.Contains(text, "confidence=exact") {
		t.Fatalf("Charge.Capture:\n%s", text)
	}
	if i, j := strings.Index(text, "SOURCE EVIDENCE"), strings.Index(text, "func (c *Charge) Capture"); i < 0 || j < i {
		t.Fatalf("the dependency's own text must be under SOURCE EVIDENCE:\n%s", text)
	}

	text, _ = answer(t, fs.sess, "dependency", map[string]any{"package": "example.com/stripe", "symbol": "Refund"})
	if !strings.Contains(text, "declares nothing exported named Refund") {
		t.Fatalf("an absent name:\n%s", text)
	}

	text, res = answer(t, fs.sess, "dependency", map[string]any{"package": "example.com/other"})
	if res.IsError || !strings.HasPrefix(firstLine(text), "INCOMPLETE") || !strings.Contains(text, "deps warm") {
		t.Fatalf("a package deps.db does not hold:\n%s", text)
	}

	text, res = answer(t, fs.sess, "dependency", map[string]any{"package": "example.com/stripe", "detail": "everything"})
	if !res.IsError || !strings.Contains(text, "detail") {
		t.Fatalf("an unknown detail:\n%s", text)
	}
	if digest(t, db) != before {
		t.Fatal("the dependency tool wrote deps.db")
	}
}

// TestContextAttachesDependencySignatures: a context pack citing code that
// calls a dependency carries that call's stored signature after its own
// items, with the call sites, at high confidence; a call into the standard
// library gets none.
func TestContextAttachesDependencySignatures(t *testing.T) {
	parallelTest(t)
	root, db := depsRepo(t)
	fs := newFullServer(t, seedStripeCaller, withRepoRoot(root))
	before := digest(t, db)
	text, res := answer(t, fs.sess, "context", map[string]any{"task": "change how chargeCustomer charges", "min_confidence": "low"})
	if res.IsError {
		t.Fatal(text)
	}
	for _, want := range []string{
		"dependency_function New",
		"dependency_method Charge.Capture",
		"called at svc/pay.go:6",
		"called at svc/pay.go:8",
		"func New(key string) *Charge",
		"2 dependency signature(s)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the pack does not carry %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Println") {
		t.Errorf("a call outside the cited definition, into the standard library, was attached:\n%s", text)
	}
	if digest(t, db) != before {
		t.Fatal("context wrote deps.db")
	}
}

// TestDependencySignaturesStayOutOfAShortDeadline: audit B-1. The step had no
// budget of its own, used up the call's 60 s, and the coverage read after it
// failed. With under 5 s left it is skipped, and the answer says so.
func TestDependencySignaturesStayOutOfAShortDeadline(t *testing.T) {
	parallelTest(t)
	root, _ := depsRepo(t)
	fs := newFullServer(t, seedStripeCaller, withRepoRoot(root))
	runID, _, err := fs.srv.currentRun(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	items := []devctx.Item{{Path: "svc/pay.go", Line: 5}, {Path: "svc/pay.go", Line: 5}}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	resp := &Response{}
	fs.srv.attachDependencySignatures(ctx, runID, items, resp)
	if len(resp.Items) != 0 {
		t.Errorf("signatures were read with under 5s left: %+v", resp.Items)
	}
	if !strings.Contains(strings.Join(resp.Notes, "\n"), "Dependency signatures were not attached: less than 5s of this call was left") {
		t.Errorf("the skip is not said: %q", resp.Notes)
	}

	resp = &Response{}
	fs.srv.attachDependencySignatures(context.Background(), runID, items, resp)
	if len(resp.Items) != 2 {
		t.Fatalf("with time to spare: want New and Charge.Capture once each, got %+v", resp.Items)
	}
}

// A package that is not an import in any ecosystem deps.db reads is the
// caller's mistake: invalid_argument, not internal (E2E D17).
func TestDependencyRefusesANonImportAsInvalid(t *testing.T) {
	parallelTest(t)
	root, _ := depsRepo(t)
	fs := newFullServer(t, seedStripeCaller, withRepoRoot(root))
	text, res := answer(t, fs.sess, "dependency", map[string]any{"package": "net/http"})
	if !res.IsError || !strings.Contains(text, "error_code: invalid_argument") || strings.Contains(text, "error_code: internal") {
		t.Fatalf("net/http:\n%s", text)
	}
}
