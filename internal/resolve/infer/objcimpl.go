package infer

import (
	"path"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// objcImplementation finds the method an Objective-C message runs when the
// resolver bound it to a declaration in a class's @interface in a header. The
// header declares the method; the class's @implementation, in a .m or .mm file,
// defines it, and that is the code the message reaches. The call is recorded
// against both: the declaration is the contract a reader looks up, the
// definition is what executes.
//
// The definition must be a member of the class of the same qualified name and
// of the same kind (a `+` class method or a `-` instance method),
// in a file of the header's stem (Foo.h and Foo.m, in any directory) or in the
// header's own directory, and there must be exactly one: two implementations
// of one class name are two classes, and which one the build links is not in
// the source.
func objcImplementation(spec LanguageSpec, decl registry.SymbolIndexEntry, cands []registry.SymbolIndexEntry) (registry.SymbolIndexEntry, bool) {
	if spec.Name != "objc" || path.Ext(decl.FilePath) != ".h" || !isCallableKind(decl.Kind) {
		return registry.SymbolIndexEntry{}, false
	}
	owner := ownerQual(decl)
	if owner == "" {
		return registry.SymbolIndexEntry{}, false
	}
	stem := strings.TrimSuffix(path.Base(decl.FilePath), ".h")
	dir := path.Dir(decl.FilePath)
	var found []registry.SymbolIndexEntry
	for _, c := range cands {
		ext := path.Ext(c.FilePath)
		if (ext != ".m" && ext != ".mm") || c.Name != decl.Name || !isCallableKind(c.Kind) || ownerQual(c) != owner || c.Singleton != decl.Singleton {
			continue
		}
		if strings.TrimSuffix(path.Base(c.FilePath), ext) != stem && path.Dir(c.FilePath) != dir {
			continue
		}
		found = append(found, c)
	}
	if len(found) > 1 && decl.ParamCount != model.ArityUnknown {
		// `transformerUsingForwardBlock:` and
		// `transformerUsingForwardBlock:reverseBlock:` share the name the index
		// gives them; the number of parameters tells them apart.
		var same []registry.SymbolIndexEntry
		for _, c := range found {
			if c.ParamCount == decl.ParamCount {
				same = append(same, c)
			}
		}
		found = same
	}
	if len(found) != 1 {
		return registry.SymbolIndexEntry{}, false
	}
	return found[0], true
}
