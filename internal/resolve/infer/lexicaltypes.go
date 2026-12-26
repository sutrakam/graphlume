package infer

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # A type name is looked up from the namespaces around the call
//
//	module A; class Store ... end; end
//	module B; class Store ... end
//	          class Uses; def run; Store.new; end; end; end
//
// `Store` in B::Uses is B::Store: Crystal looks a constant up in the namespace the
// code is in, then in each one around that, then at the top. A path (`A::Store`) is
// looked up the same way, whole. Zig's containers are read alike: `H` in a function
// of B is the H declared in B, not the one a struct above declares.
//
// The definition's qualified name says which namespace it is in, so the rule compares
// names and never falls back on which of two types comes first in the file.

// lexicalTypeLanguages are the languages whose type names lexicalTypes reads.
var lexicalTypeLanguages = map[string]bool{"crystal": true, "zig": true}

// lexicalTypes returns the definitions of one type a name denotes where the call is
// written, and seen true when a namespace around the call declares it. With none, a
// name only one type bears is that type still, reached in a way that is not read here
// (`include A`, `const H = B.H`), and is returned with seen false. Several are none.
func (c call) lexicalTypes(name string, types []registry.SymbolIndexEntry) (near []registry.SymbolIndexEntry, seen bool) {
	tail := name
	if n := len(c.written); c.spec.Name == "crystal" && n > 1 && c.written[n-1] == name {
		tail = strings.Join(c.written, ".")
	}
	var fit []registry.SymbolIndexEntry
	best := -1
	for _, s := range types {
		qual, ok := qualOf(s)
		if !ok {
			continue
		}
		outer, inner := strings.CutSuffix(qual, "."+tail)
		if !inner {
			if qual != tail {
				continue
			}
			outer = ""
		}
		fit = append(fit, s)
		if c.spec.Name == "zig" && s.FileID != c.fr.FileID {
			// Another file's names are reached through its import.
			continue
		}
		switch d := scopeDepth(c.scope, outer); {
		case d < 0 || d < best:
		case d > best:
			near, best = append(near[:0:0], s), d
		default:
			near = append(near, s)
		}
	}
	if len(near) > 0 {
		if c.spec.Name == "zig" && len(near) > 1 {
			// Two of one name in one file are the locals of two test blocks.
			return nil, false
		}
		return near, true
	}
	for _, s := range fit {
		if qualName(s) != qualName(fit[0]) {
			return nil, false
		}
	}
	return fit, false
}

// scopeDepth is how deep a namespace around scope is: 0 for the top, -1 for one that
// is not around it. What a function declares is around the function's own code.
func scopeDepth(scope, outer string) int {
	if outer == "" {
		return 0
	}
	if scope == outer || strings.HasPrefix(scope, outer+".") || outer == scope+"."+localsSegment {
		return 1 + strings.Count(outer, ".")
	}
	return -1
}

// qualName is a definition's qualified name without its file.
func qualName(s registry.SymbolIndexEntry) string {
	q, _ := qualOf(s)
	return q
}

// typeAt is the type a group of definitions of one qualified name declares.
func typeAt(name string, group []registry.SymbolIndexEntry) typeRef {
	first := earliest(group)
	return typeRef{name: name, fileID: first.FileID, filePath: first.FilePath, qual: qualName(first), strong: true,
		module: first.Kind == string(model.KindPackage)}
}

// zigImportedType finds the type a name imports from a file of the repository:
// `const S = @import("s.zig").S;`, or `const S = mod.S;` where mod is an import.
func (r *Resolver) zigImportedType(c call, name string) (typeRef, bool) {
	if c.spec.Name != "zig" {
		return typeRef{}, false
	}
	idx := c.imports.members[name]
	if len(idx) != 1 {
		return typeRef{}, false
	}
	exported := name
	if ren, ok := c.imports.renamed[name]; ok {
		exported = ren.exported
	}
	m := r.moduleOf(c.spec, c.fr.Path, c.imports.imports[idx[0]].raw)
	if m.contains == nil {
		return typeRef{}, false
	}
	var found []registry.SymbolIndexEntry
	look := c.symbols[exported]
	if len(look) == 0 && c.typesNamed != nil {
		look = c.typesNamed(exported)
	}
	for _, s := range look {
		if isTypeKind(s.Kind) && m.contains(s) && qualName(s) == exported {
			found = append(found, s)
		}
	}
	if len(found) != 1 {
		return typeRef{}, false
	}
	return typeAt(exported, found), true
}

// zigOwnStruct binds `self.f()` in a function of a struct that has no name to be a
// type by: the file itself, which is one when it declares fields at its top, and the
// struct a generic function returns (`fn List(T) type { return struct { ... } }`).
func (c call) zigOwnStruct() (decision, bool) {
	if c.spec.Name != "zig" || c.scope == "" {
		return decision{}, false
	}
	around := c.scope[:len(c.scope)-len(lastQualSegment(c.scope))]
	if around == "" {
		fields := false
		for _, s := range c.fr.Symbols {
			if s.Kind == string(model.KindField) && s.FQN == c.fr.Path+":"+s.Name {
				fields = true
				break
			}
		}
		if !fields {
			return decision{}, false
		}
	}
	var here []registry.SymbolIndexEntry
	for _, s := range c.cands {
		if s.FileID == c.fr.FileID && isCallableKind(s.Kind) && qualName(s) == around+c.ref.Name {
			here = append(here, s)
		}
	}
	if len(here) != 1 {
		return decision{}, false
	}
	return bound(candidate{here[0], model.ConfidenceHigh, "declared by the struct the call is written in"}), true
}
