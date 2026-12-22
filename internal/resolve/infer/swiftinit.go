package infer

import (
	"context"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # The initialiser a Swift construction runs
//
// `Foo(x: 1)` is a call written as the type's name, and in every language here
// such a call is an INSTANTIATES edge to the type: it is what "who constructs
// Foo" reads, and the one answer there is when the type declares nothing (a
// struct's memberwise initialiser). A Swift initialiser is named `init` and not
// after its type, so nothing led from the call to it. Where the type declares
// initialisers and the call's labels and argument count leave one, the call is
// recorded a second time, as a CALLS edge to that initialiser, the way an
// Objective-C message is recorded against a declaration and its definition
// (objcimpl.go). Where they leave none or several there is the first edge only.

// maxSwiftInitTypes bounds the type names whose initialisers one run holds.
const maxSwiftInitTypes = 4096

// swiftInitialiser is the initialiser a Swift call bound to a type runs. site
// is the file of the call, and same the definitions named like the type.
func (r *Resolver) swiftInitialiser(ctx context.Context, spec LanguageSpec, ref registry.Reference, site string,
	best candidate, same []registry.SymbolIndexEntry) (candidate, bool) {
	t := best.entry
	if spec.Name != "swift" || r.guide == nil || !model.SwiftLabelsKnown(ref.TypeArgs) || languageOfCandidate(t) != "swift" ||
		t.Kind != string(model.KindClass) || t.SwiftExtension {
		return candidate{}, false
	}
	if lim := r.guide.PerNameLimit(); lim > 0 && len(same) >= lim {
		// Extensions of the type may be missing from the list, and an
		// initialiser as good as the one found with them.
		return candidate{}, false
	}
	qual, ok := qualOf(t)
	if !ok {
		return candidate{}, false
	}
	// The files that declare or extend the type, less those of another type of
	// its name, whose extensions there are taken to be of that one.
	other := map[int64]bool{}
	for _, s := range same {
		if isSwiftType(s) && !s.SwiftExtension && s.FileID != t.FileID {
			other[s.FileID] = true
		}
	}
	inits, err := r.swiftInitsOf(ctx, t.Name, same)
	if err != nil {
		return candidate{}, false // bound to the type, as it would be without
	}
	var fit []registry.SymbolIndexEntry
	inBody := false
	for _, s := range inits {
		owner := ownerQual(s)
		if other[s.FileID] || lastQualSegment(owner) != t.Name {
			continue
		}
		inBody = inBody || s.FileID == t.FileID && owner == qual && declaredIn(s, same) == t.ID
		if s.Private && s.FilePath != site || ref.ArgCount.Known() && !s.ParamCount.Allows(ref.ArgCount.Count()) ||
			labelsRuleOut(ref, s) || closureRulesOut(ref, s) {
			continue
		}
		fit = append(fit, s)
	}
	if len(fit) != 1 || !labelsFit(ref, fit[0]) || ownerQual(fit[0]) != qual || len(other) > 0 && fit[0].FileID != t.FileID {
		return candidate{}, false
	}
	c := candidate{fit[0], weaker(best.confidence, model.ConfidenceHigh), best.reason + ", the initialiser its argument labels single out"}
	if !inBody {
		// The type keeps the initialiser the compiler makes, which may take
		// the same labels with other types.
		c.confidence = weaker(c.confidence, model.ConfidenceMedium)
		c.reason += " (declared in an extension; the type's own is the compiler's)"
	}
	return c, true
}

func isSwiftType(s registry.SymbolIndexEntry) bool {
	return s.Kind == string(model.KindClass) && languageOfCandidate(s) == "swift"
}

// declaredIn is the type or extension record of a member's owner that it is
// written in: the last one of its file that starts before it.
func declaredIn(member registry.SymbolIndexEntry, records []registry.SymbolIndexEntry) int64 {
	var in registry.SymbolIndexEntry
	owner := ownerQual(member)
	for _, s := range records {
		if q, _ := qualOf(s); isSwiftType(s) && s.FileID == member.FileID && q == owner && s.Line <= member.Line && s.Line >= in.Line {
			in = s
		}
	}
	return in.ID
}

// swiftInitsOf is the initialisers in the files that declare or extend a type
// named name. They are asked of those files: `init` alone has more definitions
// than a candidate list holds.
func (r *Resolver) swiftInitsOf(ctx context.Context, name string, same []registry.SymbolIndexEntry) ([]registry.SymbolIndexEntry, error) {
	if got, ok := r.swiftInits[name]; ok {
		return got, nil
	}
	seen := map[int64]bool{}
	var files []int64
	for _, s := range same {
		if isSwiftType(s) && !seen[s.FileID] {
			seen[s.FileID] = true
			files = append(files, s.FileID)
		}
	}
	got, err := r.guide.InFiles(ctx, []string{"init"}, files)
	if err != nil {
		return nil, err
	}
	if r.swiftInits == nil || len(r.swiftInits) >= maxSwiftInitTypes {
		r.swiftInits = map[string][]registry.SymbolIndexEntry{}
	}
	r.swiftInits[name] = got["init"]
	return got["init"], nil
}
