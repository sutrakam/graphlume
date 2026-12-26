// Package attrib is the one rule for how sure a compiler-sourced edge is,
// given how its endpoints were found in this index. The LSP bridge and the
// SCIP importer both apply it, so the same evidence gets the same confidence
// whichever producer saw it.
package attrib

import (
	"github.com/sutrakam/graphlume/internal/engine"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Match is how an endpoint the compiler reported was found among this
// index's symbols.
type Match int

const (
	// NoMatch: not found.
	NoMatch Match = iota
	// BySymbol: by the compiler's own symbol identity (a SCIP FQN).
	BySymbol
	// ByLineAndName: a definition starts on the line and has the name.
	ByLineAndName
	// ByLine: the only definition starting on the line; the name was not
	// known or did not agree.
	ByLine
	// ByName: the only definition of that name in the file, on another line.
	ByName
	// ByEnclosing: the innermost definition whose span holds the line.
	ByEnclosing
	// ByFileAnchor: the file's own top-level code.
	ByFileAnchor
	// ByHeader: the only definition of that name whose header, from its first
	// annotation to its body, holds the line.
	ByHeader
	// ByExtent: a definition the compiler named, found by its extent in this
	// index because the compiler's indexer records none.
	ByExtent
)

func (m Match) String() string {
	switch m {
	case BySymbol:
		return "symbol"
	case ByLineAndName:
		return "line and name"
	case ByLine:
		return "line"
	case ByName:
		return "name"
	case ByEnclosing:
		return "enclosing definition"
	case ByFileAnchor:
		return "file"
	case ByHeader:
		return "declaration header"
	case ByExtent:
		return "extent"
	default:
		return "none"
	}
}

// Direct reports whether m places the endpoint exactly where the compiler did.
func (m Match) Direct() bool {
	return m == BySymbol || m == ByLineAndName || m == ByHeader || m == ByExtent
}

// Confidence is c for an edge whose least direct endpoint was found by m: an
// exact edge with a mapped endpoint is high. It never raises c. Unchanged
// with engine.edge_correctness off.
func Confidence(c model.Confidence, m Match) model.Confidence {
	if !engine.EdgeCorrectness() || c != model.ConfidenceExact || m.Direct() {
		return c
	}
	return model.ConfidenceHigh
}
