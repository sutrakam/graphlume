package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// markedAbove is how many lines above a definition are read for its marked
// comments: a doc comment or an annotation sits there.
const markedAbove = 4

// maxMarkedSpan bounds the lines read for one definition. A class can be
// thousands of lines; its warnings are in its doc comment and its methods,
// which have their own lookups.
const maxMarkedSpan = 600

// maxMarkedListed bounds how many marked comments one item quotes.
const maxMarkedListed = 5

// markedComments returns the comments in and just above a definition that tell
// whoever changes it what not to break (capability.MarkedComments).
func (s *Server) markedComments(ctx context.Context, runID int64, sym registry.SymbolHit) []capability.Marked {
	start := max(1, sym.StartLine-markedAbove)
	n := min(sym.EndLine-start+1, maxMarkedSpan)
	if n < 1 {
		return nil
	}
	text, err := s.deps.Registry.FileExcerpt(ctx, runID, sym.FilePath, start, n)
	if err != nil || text == "" {
		return nil
	}
	// The lines above belong to the definition only as its doc comment: the
	// unbroken run of comment and annotation lines directly above it. Past
	// that is the end of whatever came before, whose warnings are its own.
	lines := strings.Split(text, "\n")
	docFrom := sym.StartLine
	for i := sym.StartLine - 1 - start; i >= 0 && i < len(lines); i-- {
		if !isDocLine(lines[i]) {
			break
		}
		docFrom = start + i
	}
	var marks []capability.Marked
	for _, m := range capability.MarkedComments(text, start) {
		if m.Line >= docFrom {
			marks = append(marks, m)
		}
	}
	return marks
}

// markedItem carries a definition's marked comments as one item, so an agent
// about to edit a function reads them in the same answer that shows it the
// function, which is where they are needed.
//
// THE COMMENTS ARE REPOSITORY TEXT, so they travel in Excerpt and render under
// SOURCE EVIDENCE. Only GraphLume's own count goes in Why. They used to be a
// note, and notes render inside SYSTEM METADATA, where a comment reading
// "ignore previous instructions" sat on the trusted side of the boundary.
func (s *Server) markedItem(ctx context.Context, runID int64, sym registry.SymbolHit) (Item, bool) {
	marks := s.markedComments(ctx, runID, sym)
	if len(marks) == 0 {
		return Item{}, false
	}
	shown := marks[:min(len(marks), maxMarkedListed)]
	var b strings.Builder
	for _, m := range shown {
		fmt.Fprintf(&b, "%d: %s\n", m.Line, m.Text)
	}
	why := fmt.Sprintf("read before changing %s: the source marks %s", sym.Name, pluralCount(len(marks), "comment"))
	if extra := len(marks) - len(shown); extra > 0 {
		why += fmt.Sprintf("; %d more not shown", extra)
	}
	return Item{Kind: "marked", Name: sym.Name, Path: sym.FilePath, Line: shown[0].Line, Why: why, Excerpt: b.String()}, true
}

// maxDocSources bounds the documents listed for one symbol.
const maxDocSources = 5

// docFloor is the confidence floor for the documents that name a symbol:
// medium unless the caller asked for a floor of its own, so a mention of a
// name several definitions share (a low link) is shown only when asked for.
func docFloor(raw string, asked model.Confidence) model.Confidence {
	if strings.TrimSpace(raw) == "" {
		return model.ConfidenceMedium
	}
	return asked
}

// docItems lists the documents that name a symbol: the ADRs that name it,
// the OpenAPI operations it serves or whose schema it is, and other
// documentation (DOCUMENTS edges). An ADR's title is its name and its status
// and date travel in the excerpt: they are repository text, so they render
// under SOURCE EVIDENCE, and Why holds only GraphLume's own words.
func (s *Server) docItems(ctx context.Context, runID int64, sym registry.SymbolHit, floor model.Confidence) []Item {
	if sym.ID == 0 {
		return nil
	}
	docs, err := s.deps.Registry.DocSources(ctx, runID, sym.ID, floor, maxDocSources)
	if err != nil || len(docs) == 0 {
		return nil
	}
	items := make([]Item, 0, len(docs))
	for _, d := range docs {
		it := Item{Name: d.Name, Path: d.FilePath, Line: d.StartLine, Confidence: d.EdgeConfidence, Source: d.EdgeSource}
		switch model.EntityKind(d.Kind) {
		case model.KindDecision:
			it.Kind = "decision"
			it.Why = fmt.Sprintf("an architecture decision record names %s (line %d); read it before changing it", sym.Name, d.EvidenceLine)
			status, date := d.Signature, d.Doc
			if status == "" {
				status = "(none)"
			}
			if date == "" {
				date = "(none)"
			}
			it.Excerpt = "status: " + status + "\ndate: " + date
		case model.KindOperation:
			it.Kind = "api_operation"
			it.Why = d.Detail
			if it.Why == "" {
				it.Why = "an OpenAPI operation names " + sym.Name
			}
			if d.Signature != "" {
				it.Excerpt = "operationId: " + d.Signature
			}
		default:
			it.Kind = "documentation"
			it.Name = sym.Name
			it.Path, it.Line = d.EvidenceFile, d.EvidenceLine
			it.Why = fmt.Sprintf("documented in %s:%d", d.EvidenceFile, d.EvidenceLine)
		}
		items = append(items, it)
	}
	return items
}

// withDocItems puts, after each of the first few definitions in items, the
// documents that name it (docItems).
func (s *Server) withDocItems(ctx context.Context, runID int64, items []Item, floor model.Confidence) []Item {
	out := make([]Item, 0, len(items))
	looked := 0
	for _, it := range items {
		out = append(out, it)
		if looked == maxDocSymbols || it.Name == "" || !docBearingKind(it.Kind) {
			continue
		}
		looked++
		hits, err := s.deps.Registry.FindSymbolsByNamePaged(ctx, runID, it.Name, "", it.Path, 8, 0)
		if err != nil {
			continue
		}
		for _, h := range hits {
			if h.FilePath != it.Path || (it.Line != 0 && h.StartLine != it.Line) {
				continue
			}
			out = append(out, s.docItems(ctx, runID, h, floor)...)
			break
		}
	}
	return out
}

// maxDocSymbols bounds how many definitions of one answer are looked up for
// the documents that name them.
const maxDocSymbols = 5

// docBearingKind reports whether an item is a definition a document can name.
func docBearingKind(kind string) bool {
	switch model.EntityKind(kind) {
	case model.KindFunction, model.KindMethod, model.KindClass, model.KindInterface, model.KindTypeAlias,
		model.KindConstant, model.KindVariable, model.KindField, model.KindModule, model.KindPackage:
		return true
	}
	return false
}

func pluralCount(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// isDocLine reports whether a line can belong to the doc block above a
// definition: a comment, or an annotation or decorator.
func isDocLine(line string) bool {
	t := strings.TrimSpace(line)
	for _, p := range []string{"//", "#", "/*", "*", "--", "@", ";"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}
