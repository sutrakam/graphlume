package infer

import (
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # `ns::f()` in C++
//
// A C++ namespace is a name the declarations of several files share, and not a
// file: `YAML::Load(text)` is the `Load` that a file declaring `namespace YAML`
// defines. The index records a namespace as a package symbol and qualifies a
// function by the classes around it, never by the namespace, so the shaped
// rules that bind `Type::member()` find no member of a package, and the
// module-by-file-stem rule looks for a file called `YAML`.
//
// A call written `ns::f()` binds here to a function or a constructible type
// named f, defined in a file that declares the namespace ns (the call's last
// qualifier, `util` in `geo::util::f()`), or one written out of line as
// `ns::f`. Only when no class of that name exists: `Stack::Push()` is a member
// call, and the type rules own it.
//
// The namespace is evidence of where the name lives, not proof: two namespaces
// of one name in two libraries, and a file that declares ns for another
// function, are the cases it can get wrong. The binding is therefore `high`
// only when exactly one definition of the name sits in the files that declare
// the namespace, or the argument count picks one of an overload set in a
// single file; otherwise it is the overload rule's `low`, or ambiguous.
func (r *Resolver) cppNamespaceCall(c call, segs []string) (decision, bool) {
	if (c.spec.Name != "cpp" && c.spec.Name != "cuda" && c.spec.Name != "hlsl") || len(segs) == 0 {
		return decision{}, false
	}
	ns := segs[len(segs)-1]
	declaring := map[int64]bool{}
	for _, s := range c.symbols[ns] {
		switch {
		case s.Kind == string(model.KindPackage):
			declaring[s.FileID] = true
		case isTypeKind(s.Kind):
			// A class, struct or alias of that name: the type rules own this call.
			return decision{}, false
		}
	}
	if len(declaring) == 0 {
		return decision{}, false
	}
	var group []registry.SymbolIndexEntry
	for _, s := range c.cands {
		if !isCallableKind(s.Kind) && !isConstructible(s) {
			continue
		}
		if _, isLocal := localScope(s); isLocal {
			continue
		}
		if owner, member := memberOwner(s); member && owner != ns {
			continue
		}
		if declaring[s.FileID] || ownerQual(s) == ns {
			group = append(group, s)
		}
	}
	if len(group) == 0 {
		return decision{}, false
	}
	if cand, ok := callableFirst(c, group, ruleNamespace); ok {
		if len(group) > 1 && cand.confidence == model.ConfidenceHigh && !sameFile(group) {
			// The name is defined in several files that declare the namespace,
			// and the argument count alone chose one.
			cand.confidence = model.ConfidenceMedium
		}
		return bound(cand), true
	}
	return ambiguousCall, true
}

// sameFile reports whether every symbol of a group is in one file.
func sameFile(group []registry.SymbolIndexEntry) bool {
	for _, s := range group[1:] {
		if s.FileID != group[0].FileID {
			return false
		}
	}
	return true
}
