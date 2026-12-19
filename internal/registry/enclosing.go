package registry

import (
	"sort"

	"github.com/sutrakam/graphlume/pkg/model"
)

// This file is the one statement of which symbol an edge written at a
// position starts from. The heuristic resolver (internal/resolve/infer) and
// the importer of compiler facts (internal/resolve/scipimport) both ask it,
// so a call the two of them see is attributed to the same caller.

// SortEnclosing puts symbols in the order FileSymbols returns them, for a
// caller that read them another way. See FileSymbols for why the order is
// total.
func SortEnclosing(symbols []EnclosingSymbol) {
	sort.Slice(symbols, func(i, j int) bool {
		a, b := symbols[i], symbols[j]
		switch {
		case a.StartLine != b.StartLine:
			return a.StartLine < b.StartLine
		case a.EndLine != b.EndLine:
			return a.EndLine > b.EndLine
		case (a.EndCol == 0) != (b.EndCol == 0):
			return a.EndCol != 0
		case a.StartCol != b.StartCol:
			return a.StartCol < b.StartCol
		case a.EndCol != b.EndCol:
			return a.EndCol > b.EndCol
		case a.Kind != b.Kind:
			return a.Kind < b.Kind
		case a.FQN != b.FQN:
			return a.FQN < b.FQN
		}
		return a.ID < b.ID
	})
}

// EnclosingAt finds the innermost symbol whose line span contains line, and
// tells apart by column the definitions that sit whole on that line.
//
// Symbols arrive in FileSymbols order, so keeping the last match yields the
// innermost. Where two or more definitions sit whole on the position's line
// (`void Local() { int Add() => 1; Add(); }`, two functions side by side in
// minified code), the line cannot tell them apart and the columns do: of those
// whose columns hold the position, the one that starts furthest right is the
// answer, whatever order they arrive in. A line with fewer than two such
// definitions, a position none of them holds, and a line whose last symbol
// records no columns (one an analyser made to stand for the line) are answered
// by line alone. A symbol with no recorded end covers only its own line, not
// the rest of the file.
func EnclosingAt(symbols []EnclosingSymbol, line, col int) (int64, bool) {
	var best int64
	var inCol EnclosingSymbol
	var found, held, bestOnLine bool
	onLine := 0
	for _, s := range symbols {
		if s.StartLine > line {
			break
		}
		end := s.EndLine
		if end == 0 {
			end = s.StartLine
		}
		if line > end {
			continue
		}
		best, found = s.ID, true
		bestOnLine = s.StartLine == line && s.EndLine == line && s.EndCol > 0 && s.Kind != FileCallerKind
		if bestOnLine {
			onLine++
			if s.StartCol <= col && col <= s.EndCol && (!held || s.StartCol >= inCol.StartCol) {
				inCol, held = s, true
			}
		}
	}
	if bestOnLine && onLine >= 2 && held {
		return inCol.ID, true
	}
	return best, found
}

// written reports whether s is a definition written in the source with a
// span of its own: not the file's synthetic caller, and not a symbol an
// analyser made to stand for a line (an endpoint for a route decorator), which
// records no columns.
func written(s EnclosingSymbol) bool {
	return s.EndLine != 0 && s.EndCol != 0 && s.Kind != FileCallerKind && !standIn(s)
}

// standIn reports whether s is the endpoint an analyser made for a route. It
// names a URL, not code, and no call starts from it.
func standIn(s EnclosingSymbol) bool { return s.Kind == string(model.KindEndpoint) }

// holds reports whether the position lies inside s, by line and column.
func holds(s EnclosingSymbol, line, col int) bool {
	afterStart := s.StartLine < line || (s.StartLine == line && s.StartCol <= col)
	beforeEnd := s.EndLine > line || (s.EndLine == line && s.EndCol >= col)
	return afterStart && beforeEnd
}

// startsAfter reports whether a starts later in the file than b.
func startsAfter(a, b EnclosingSymbol) bool {
	return a.StartLine > b.StartLine || (a.StartLine == b.StartLine && a.StartCol > b.StartCol)
}

// definitionAt is the index of the innermost written definition that holds
// the position by line AND column, skipping the symbol with id skip. Of those
// that hold it, the one that starts last; between two with one start, the
// later in FileSymbols order.
func definitionAt(symbols []EnclosingSymbol, line, col int, skip int64) (int, bool) {
	at, found := 0, false
	for i, s := range symbols {
		if s.StartLine > line {
			break
		}
		if s.ID == skip || !written(s) || !holds(s, line, col) {
			continue
		}
		if !found || !startsAfter(symbols[at], s) {
			at, found = i, true
		}
	}
	return at, found
}

// HeaderScope is the symbol a reference written in a definition's header
// starts from: the scope the definition is written in, because that is the
// code that runs the header. Python evaluates `@app.get("/items")` and
// `= Depends(get_db)` when the `def` statement runs, in the function or class
// body or module that holds the statement, and never when the function is
// called.
//
// A decorator is outside the definition it decorates, so its scope is the
// innermost written definition that holds it. A signature is inside, so its
// scope is the innermost one that holds the definition that holds it. A symbol
// an analyser made to stand for the line (the endpoint of a route decorator)
// is never the answer: it is not code that runs. found is false when the scope
// is the file's own code, which the caller names (FileRefs.FileCaller).
func HeaderScope(symbols []EnclosingSymbol, line, col int, part model.HeaderPart) (int64, bool) {
	i, found := definitionAt(symbols, line, col, 0)
	if !found {
		return 0, false
	}
	if part != model.HeaderSignature {
		return symbols[i].ID, true
	}
	owner := symbols[i]
	j, found := definitionAt(symbols, owner.StartLine, owner.StartCol, owner.ID)
	if !found {
		return 0, false
	}
	return symbols[j].ID, true
}

// NestedIn is the innermost written definition that holds the position, when
// it is one written inside the symbol outer and not outer itself. A compiler
// index may record an extent only for the definitions it exports, so a call in
// `function outer() { function inner() { helper() } }` reaches the importer
// placed in outer; the index holds inner, and inner is the caller. found is
// false when outer is already the innermost, when outer is not a symbol of
// this file, and when the position is outside outer.
func NestedIn(symbols []EnclosingSymbol, outer int64, line, col int) (int64, bool) {
	i, found := definitionAt(symbols, line, col, 0)
	if !found || symbols[i].ID == outer {
		return 0, false
	}
	inner := symbols[i]
	for _, s := range symbols {
		if s.ID != outer {
			continue
		}
		if !written(s) || !holds(s, inner.StartLine, inner.StartCol) || !holds(s, inner.EndLine, inner.EndCol) {
			return 0, false
		}
		// Two symbols of one span (a constant and the component it holds) are
		// beside each other, not one inside the other.
		same := s.StartLine == inner.StartLine && s.StartCol == inner.StartCol &&
			s.EndLine == inner.EndLine && s.EndCol == inner.EndCol
		return inner.ID, !same
	}
	return 0, false
}

// DefinitionAt is the innermost written definition that holds the position by
// line and column: the caller of a call written there, chosen by where the
// call is and never by a name. found is false when the position is in the
// file's own code.
func DefinitionAt(symbols []EnclosingSymbol, line, col int) (int64, bool) {
	i, found := definitionAt(symbols, line, col, 0)
	if !found {
		return 0, false
	}
	return symbols[i].ID, true
}

// HoldsLine reports whether the lines of the symbol id hold line. A caller
// whose lines do not hold the line of its own call is not the caller. known
// is false when id is not a written definition of symbols: a symbol whose
// extractor recorded no span says nothing about what it holds.
func HoldsLine(symbols []EnclosingSymbol, id int64, line int) (holds, known bool) {
	for _, s := range symbols {
		if s.ID == id {
			return s.StartLine <= line && line <= s.EndLine, written(s)
		}
	}
	return false, false
}

// OutsideColumns reports whether the symbol id is a written definition whose
// columns put the position outside it although its lines hold the line: a
// call on the line a function literal starts on, written before the literal
// (`r.Get("/x", mw(h), func(w, r) {`), is not the literal's. Such a position
// is answered by CallerAt, as the importer of compiler facts answers it.
func OutsideColumns(symbols []EnclosingSymbol, id int64, line, col int) bool {
	for _, s := range symbols {
		if s.ID == id {
			return written(s) && s.StartLine <= line && line <= s.EndLine && !holds(s, line, col)
		}
	}
	return false
}

// IsStandIn reports whether id is the endpoint an analyser made for a route:
// it is not code, and no call starts from it.
func IsStandIn(symbols []EnclosingSymbol, id int64) bool {
	for _, s := range symbols {
		if s.ID == id {
			return standIn(s)
		}
	}
	return false
}

// CallerAt is the definition a call written at the position starts from, by
// position alone: DefinitionAt, and for a file whose extractor recorded no
// columns the innermost definition whose lines hold the line. A route's
// endpoint is never the answer. found is false for the file's own code.
func CallerAt(symbols []EnclosingSymbol, line, col int) (int64, bool) {
	if id, ok := DefinitionAt(symbols, line, col); ok {
		return id, true
	}
	var best int64
	found := false
	for _, s := range symbols {
		if s.StartLine > line {
			break
		}
		if s.EndCol != 0 || standIn(s) || s.Kind == FileCallerKind || line > max(s.EndLine, s.StartLine) {
			continue
		}
		best, found = s.ID, true
	}
	return best, found
}

// TwinInScope chooses, among definitions of one file that a compiler names
// with one symbol (two functions `index` in a test module, each with its own
// nested `generate`), the one a use at the position reaches: the twin that
// holds the position itself, else the twin written in the innermost
// definition that holds it. found is false when no twin is told apart that
// way (all of them at the top level of the file), and the compiler's own
// choice stands.
func TwinInScope(symbols []EnclosingSymbol, twins []int64, line, col int) (int64, bool) {
	var best, scope EnclosingSymbol
	found := false
	for _, s := range symbols {
		if !written(s) || !isOneOf(twins, s.ID) {
			continue
		}
		if holds(s, line, col) {
			if !found || scope.ID != 0 || startsAfter(s, best) {
				best, scope, found = s, EnclosingSymbol{}, true
			}
			continue
		}
		if found && scope.ID == 0 {
			continue
		}
		j, in := definitionAt(symbols, s.StartLine, s.StartCol, s.ID)
		if !in || !holds(symbols[j], line, col) {
			continue
		}
		if !found || startsAfter(symbols[j], scope) {
			best, scope, found = s, symbols[j], true
		}
	}
	return best.ID, found
}

func isOneOf(ids []int64, id int64) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}
