package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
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

// docNote returns documentation or ADR references that govern this symbol,
// discovered by doclink analysis.
func (s *Server) docNote(ctx context.Context, runID int64, sym registry.SymbolHit) string {
	edges, err := s.deps.Registry.IncomingEdges(ctx, runID, sym.ID, 5, registry.EdgeFilter{Kinds: []string{string(model.EdgeDocuments), "documents"}})
	if err != nil || len(edges) == 0 {
		return ""
	}
	var docs []string
	for _, e := range edges {
		docs = append(docs, fmt.Sprintf("%s:%d", e.EvidenceFile, e.EvidenceLine))
		if len(docs) >= 3 {
			break
		}
	}
	return fmt.Sprintf("Governing Documentation: %s is documented in %s.", sym.Name, strings.Join(docs, ", "))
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
