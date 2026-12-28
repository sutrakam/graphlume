package infer

import (
	"path"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # Go: one name in files no single build holds together
//
// `trace_on.go` under `//go:build trace` and `trace_off.go` under
// `//go:build !trace` both define Trace, and the tiers take the first by path.
// The default build is the one a reader means, and the one the type checker
// reads: a binding to a definition it leaves out (OptIn) moves to the twin it
// holds, and the reason names the other. Between twins a platform chooses
// (conn_linux.go, conn_windows.go) the source does not say which is reached, so
// the binding is medium at most and says that.
//
// A twin has the same qualified name in another file of the same package. Two
// such definitions with no constraint on either do not compile, so a file whose
// constraint was not read is left as it is bound.
func goBuildTwin(fr registry.FileRefs, best candidate, named []registry.SymbolIndexEntry) candidate {
	e := best.entry
	if e.Language != "go" || e.FilePath == fr.Path {
		return best
	}
	// A file every default build holds (`//go:build !trace`) carries no flag, so
	// one constrained definition is enough to make twins of the two.
	var held, optIn []registry.SymbolIndexEntry
	constrained := false
	for _, s := range named {
		if !e.Conditional && !s.Conditional && s.ID != e.ID || !sameGoName(s, e) {
			continue
		}
		constrained = constrained || s.Conditional
		if s.OptIn {
			optIn = append(optIn, s)
		} else {
			held = append(held, s)
		}
	}
	if !constrained || len(held)+len(optIn) < 2 {
		return best
	}
	fromOptIn := goFileIsOptIn(fr)
	switch {
	case !fromOptIn && len(held) == 1:
		best.entry = held[0]
		best.reason += "; " + optIn[0].FilePath + " defines it too, for a build tag the default build does not have"
		return best
	case !fromOptIn && e.OptIn && len(held) > 0:
		best.entry = held[0]
	}
	best.confidence = weaker(best.confidence, model.ConfidenceMedium)
	best.reason += " (one of several definitions under build constraints; the build picks one)"
	return best
}

// inGoDefaultBuild drops the candidates the default build leaves out that have
// a twin in it, for a file that is in the default build itself. cands is
// filtered in place.
func inGoDefaultBuild(fr registry.FileRefs, cands []registry.SymbolIndexEntry) []registry.SymbolIndexEntry {
	left := false
	for _, s := range cands {
		left = left || s.OptIn
	}
	if !left || goFileIsOptIn(fr) {
		return cands
	}
	held := make([]bool, len(cands))
	for i, s := range cands {
		held[i] = true
		for _, o := range cands {
			if s.OptIn && !o.OptIn && sameGoName(o, s) {
				held[i] = false
			}
		}
	}
	kept := cands[:0]
	for i, s := range cands {
		if held[i] {
			kept = append(kept, s)
		}
	}
	return kept
}

// goFileIsOptIn reports that the default build leaves the file out. The flag is
// on every definition of one.
func goFileIsOptIn(fr registry.FileRefs) bool {
	for _, s := range fr.Symbols {
		if s.OptIn {
			return true
		}
	}
	return false
}

// sameGoName reports two definitions of one qualified name in one package.
func sameGoName(a, b registry.SymbolIndexEntry) bool {
	if a.Language != "go" || path.Dir(a.FilePath) != path.Dir(b.FilePath) ||
		strings.HasSuffix(a.FilePath, "_test.go") != strings.HasSuffix(b.FilePath, "_test.go") {
		return false
	}
	qa, okA := qualOf(a)
	qb, okB := qualOf(b)
	return okA && okB && qa == qb
}
