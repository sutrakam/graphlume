package infer

import (
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # Definitions nested in functions and blocks
//
// The parser reads which declaration a bare name means at the place it is
// written (internal/parse/locals.go) and says so in one of three ways, each of
// which is a fact about the language's scoping and not a likelihood:
//
//   - Nested: the name means the definition that starts at ValueLine and
//     ValueCol, whatever else has the name;
//   - NestedOwner: the type the call is made on is that definition, so the
//     member reached is the one it declares;
//   - Outside: the reference is in none of the functions and blocks that nest a
//     definition of the name, so it reaches none of those.

// nestedDefinition returns the definition a reference is known to mean, or the
// member its type declares. ok is false when the index holds none, and the
// ordinary rules then decide.
func nestedDefinition(fr registry.FileRefs, ref registry.Reference, cands []registry.SymbolIndexEntry) (candidate, bool) {
	switch {
	case ref.Nested:
		for _, c := range cands {
			if c.FileID == fr.FileID && c.Line == ref.ValueLine && c.Col == ref.ValueCol {
				return candidate{c, model.ConfidenceHigh, "defined in the enclosing function or block"}, true
			}
		}
	case ref.NestedOwner:
		owner := nestedOwner(fr, ref)
		var owned []registry.SymbolIndexEntry
		for _, c := range cands {
			if owner != "" && c.FileID == fr.FileID && c.FQN == owner+"."+c.Name {
				owned = append(owned, c)
			}
		}
		if first, ok := firstDeclaration(owned); ok {
			return candidate{first, model.ConfidenceHigh, "declared on the type defined in the enclosing function or block"}, true
		}
	}
	return candidate{}, false
}

func nestedOwner(fr registry.FileRefs, ref registry.Reference) string {
	for _, s := range fr.Symbols {
		if s.StartLine == ref.ValueLine && s.StartCol == ref.ValueCol {
			return s.FQN
		}
	}
	return ""
}

// withoutNested drops what the file's own functions and blocks define.
func withoutNested(fileID int64, cands []registry.SymbolIndexEntry) []registry.SymbolIndexEntry {
	kept := cands[:0:0]
	for _, c := range cands {
		if c.FileID == fileID {
			if _, nested := localScope(c); nested {
				continue
			}
		}
		kept = append(kept, c)
	}
	return kept
}
