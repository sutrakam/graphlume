package infer

import (
	"path"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// C# names a generic class and a non-generic one of the same name apart by
// whether type arguments are written: `Policy.Handle<E>()` is a static method
// of the class Policy, and `Policy<int>.Handle<E>()` one of Policy<TResult>.
// The two are often declared in one file, so their members carry one
// qualified name (path:Policy.Handle) and the type lookup alone cannot tell
// them apart.

// twinParts reports the top-level class declarations of name, split into
// non-generic and generic ones.
func (c call) twinParts(name string) (plain, generic []registry.SymbolIndexEntry) {
	for _, s := range c.symbols[name] {
		if !isConstructibleKind(s.Kind) || s.FQN != s.FilePath+":"+name || !c.spec.canBind(s, model.EdgeReferences) {
			continue
		}
		if s.Generic {
			generic = append(generic, s)
		} else {
			plain = append(plain, s)
		}
	}
	return plain, generic
}

// withoutTwinMembers drops from the candidates the members declared in the
// part of the other kind (generic or not) of the class `name` than the call's
// receiver names. A member belongs to the nearest declaration of the class
// before it in its file. Nothing is dropped unless the repository declares
// both kinds.
func (c call) withoutTwinMembers(name string) []registry.SymbolIndexEntry {
	plain, generic := c.twinParts(name)
	if len(plain) == 0 || len(generic) == 0 {
		return c.cands
	}
	parts := append(append([]registry.SymbolIndexEntry(nil), plain...), generic...)
	want := c.ref.ReceiverGeneric
	out := make([]registry.SymbolIndexEntry, 0, len(c.cands))
	for _, m := range c.cands {
		if m.FQN != m.FilePath+":"+name+"."+m.Name {
			out = append(out, m)
			continue
		}
		var owner registry.SymbolIndexEntry
		found := false
		for _, p := range parts {
			if p.FileID == m.FileID && p.Line <= m.Line && (!found || p.Line > owner.Line) {
				owner, found = p, true
			}
		}
		if !found || owner.Generic == want {
			out = append(out, m)
		}
	}
	return out
}

// partialAcrossDirs binds a call on a class name declared as several parts in
// several directories, which the type lookup leaves unidentified because it
// takes one directory for one type: Polly's `public partial class Policy` is
// written in Policy.cs and in one file per feature folder (NoOp/, Retry/),
// and `Policy.NoOp()` reaches the part in NoOp/. Every declaration of the
// name must be a top-level class of the kind the receiver names (generic or
// not), and the member must be declared in the parts of one directory only.
// Two unrelated classes of one name in two projects look the same from here,
// so the binding is medium at most.
func (r *Resolver) partialAcrossDirs(c call, name string) (decision, bool) {
	if c.spec.Name != "c_sharp" || c.ref.ReceiverKind != model.ReceiverName {
		return decision{}, false
	}
	plain, generic := c.twinParts(name)
	parts := plain
	if c.ref.ReceiverGeneric {
		parts = generic
	}
	if len(parts) == 0 {
		return decision{}, false
	}
	// Any other type of the name (nested, an interface, a namespace) leaves
	// the name ambiguous as it was.
	for _, s := range c.symbols[name] {
		if isTypeKind(s.Kind) && c.spec.canBind(s, model.EdgeReferences) && (!isConstructibleKind(s.Kind) || s.FQN != s.FilePath+":"+name) {
			return decision{}, false
		}
	}
	files := map[int64]registry.SymbolIndexEntry{}
	for _, p := range parts {
		if _, ok := files[p.FileID]; !ok {
			files[p.FileID] = p
		}
	}
	cc := c
	cc.cands = c.withoutTwinMembers(name)
	var part registry.SymbolIndexEntry
	dir := ""
	for _, m := range cc.cands {
		p, ok := files[m.FileID]
		if !ok || !isCallableKind(m.Kind) || m.FQN != m.FilePath+":"+name+"."+m.Name {
			continue
		}
		if dir != "" && path.Dir(m.FilePath) != dir {
			return decision{}, false
		}
		if dir == "" {
			dir, part = path.Dir(m.FilePath), p
		}
	}
	if dir == "" {
		return decision{}, false
	}
	t := typeRef{name: name, fileID: part.FileID, filePath: part.FilePath, qual: name, strong: true}
	d, ok := cc.bindMember(t, ruleNamedType)
	if !ok || d.verdict != verdictBound {
		return decision{}, false
	}
	if d.best.confidence.AtLeast(model.ConfidenceMedium) {
		d.best.confidence = model.ConfidenceMedium
	}
	if d.typeConf != "" && d.typeConf.AtLeast(model.ConfidenceMedium) {
		d.typeConf = model.ConfidenceMedium
	}
	d.best.reason += ", one part of a partial class declared in several directories"
	return d, true
}
