package parse

// A file the pure-Go runtime failed on, or ran out of budget for, is handed to
// the C tree-sitter runtime in a `-tags cgo_parser` build (fallbackBackend is
// nil in the default build, so nothing here runs there).
//
// The C runtime's reading is shape recovery, not a replacement parser: the
// seam carries definitions, call references and imports, never receivers,
// arity, flags or qualified names. So its definitions are medium, its calls
// carry an opaque receiver, the file stays partial with the pure-Go runtime's
// reason, and the note says what was read instead. A clean parse (ok, or
// partial for syntax errors) is never replaced.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/langdetect"
	"github.com/sutrakam/graphlume/internal/notebook"
	"github.com/sutrakam/graphlume/pkg/model"
)

// sizedFactsBackend is a Backend whose Facts can be given the size limit the
// registry was configured with, in place of its own default.
type sizedFactsBackend interface {
	factsWithin(ctx context.Context, lang string, src []byte, maxBytes int) (*Facts, error)
}

// withBackendFallback returns res, or res with the C runtime's reading of src
// when the pure-Go runtime failed on it or ran out of budget. src is the
// source as Parse was given it, before notebook conversion and lone-CR
// normalisation; the C runtime reads it lone-CR-normalised too, so its
// ranges agree with the pure-Go runtime's. limit bounds the C runtime's parse
// and queries, and maxBytes is the registry's size limit, which the C runtime
// applies in place of its default.
//
// A cancelled ctx is returned as the error with no result, as parseFile
// returns it: a cancellation is the caller's, not a fact about the file.
func withBackendFallback(ctx context.Context, res *Result, path string, src []byte, limit time.Duration, maxBytes int) (*Result, error) {
	if res.Status != StatusFailed && (res.Status != StatusPartial || res.Reason != model.ParseReasonBudgetExceeded) {
		return res, nil
	}
	if notebook.Is(path) {
		// A notebook's converted source is not what the C runtime would read.
		return res, nil
	}
	b := fallbackBackend()
	if b == nil || !b.Supports(res.Language) {
		return res, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var facts *Facts
	var err error
	cleanSrc := langdetect.BlankBOM(normalizeLoneCR(src))
	if sb, ok := b.(sizedFactsBackend); ok {
		facts, err = sb.factsWithin(fctx, res.Language, cleanSrc, maxBytes)
	} else {
		facts, err = b.Facts(fctx, res.Language, cleanSrc)
	}
	if cerr := ctx.Err(); cerr != nil {
		// Only the caller's own cancellation; limit running out is the C
		// runtime's failure on this file and is noted below.
		return nil, cerr
	}
	if err == nil && facts == nil {
		err = errors.New("no result")
	}
	if err != nil {
		appendNote(res, "; the C tree-sitter runtime could not read it either: "+err.Error())
		return res, nil
	}
	if len(facts.Symbols) < len(res.Symbols) {
		return res, nil
	}

	syms := make([]model.Symbol, 0, len(facts.Symbols))
	for _, s := range facts.Symbols {
		syms = append(syms, model.Symbol{
			Kind:       s.Kind,
			Name:       s.Name,
			Range:      s.Range,
			Confidence: model.ConfidenceMedium,
			Source:     model.SourceSourceCode,
			Exported:   isExported(s.Name),
		})
	}
	refs := make([]Reference, 0, len(facts.References))
	for _, r := range facts.References {
		ref := Reference{Name: r.Name, Kind: r.Kind, Range: r.Range}
		if r.Kind == "reference.call" {
			// The C runtime did not read the receiver: never claim one.
			ref.Receiver, ref.ReceiverKind = model.OpaqueReceiver, model.ReceiverExpr
		}
		refs = append(refs, ref)
	}
	imports := fixImports(res.Language, path, facts.Imports)

	res.Symbols, res.References, res.Imports = syms, refs, imports
	res.Status = StatusPartial
	if res.RecoveredByShape > 0 {
		// The line-shape definitions were replaced: neither the count nor the
		// note about them is true of this result any more.
		if res.Err != nil {
			res.Err = errors.New(strings.Replace(res.Err.Error(), recoveredNote(res.RecoveredByShape), "", 1))
		}
		res.RecoveredByShape = 0
	}
	res.RecoveredByBackend = len(syms)
	appendNote(res, fmt.Sprintf("; read by the C tree-sitter runtime instead: %d definitions, %d references, %d imports (no receivers, arity or qualified names)",
		len(syms), len(refs), len(imports)))
	return res, nil
}

// appendNote adds note to res.Err, creating it when nil.
func appendNote(res *Result, note string) {
	if res.Err == nil {
		res.Err = errors.New(note[2:])
		return
	}
	res.Err = fmt.Errorf("%w%s", res.Err, note)
}
