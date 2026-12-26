package infer

import (
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// namespaceFunction binds `Fmt.money()` where Fmt is a TypeScript namespace
// (`namespace Fmt { export function money() {} }`) to the function of that name
// written in it. A function in a namespace has no owner in its qualified name.
// In the calling file its lines say whether it is inside. In another file the
// name must have one definition at the top level of the file, on a line after
// the namespace starts: the compiler accepts the call only where the namespace
// has the member.
func (c call) namespaceFunction(ns typeRef) (decision, bool) {
	start, end := 0, 0
	for _, s := range c.named(ns.name) {
		if s.FileID == ns.fileID && s.Kind == string(model.KindPackage) && s.FQN == ns.filePath+":"+ns.qual {
			start = s.Line
			break
		}
	}
	if start == 0 {
		return decision{}, false
	}
	if ns.fileID == c.fr.FileID {
		for _, s := range c.fr.Symbols {
			if s.StartLine == start && s.Kind == string(model.KindPackage) && s.Name == ns.name {
				end = s.EndLine
			}
		}
	}
	var inside []registry.SymbolIndexEntry
	for _, s := range c.cands {
		if s.FileID != ns.fileID || !isModuleLevel(s) || s.Line < start || end != 0 && s.Line > end {
			continue
		}
		if isCallableKind(s.Kind) || s.Kind == string(model.KindConstant) || s.Kind == string(model.KindClass) {
			inside = append(inside, s)
		}
	}
	if len(inside) != 1 {
		return decision{}, false
	}
	return bound(candidate{inside[0], model.ConfidenceHigh, ruleNamespace}), true
}

// importedNamespace is namespaceFunction for a namespace the file imports by
// name and mentions nowhere else, whose definition is then not loaded yet.
func (r *Resolver) importedNamespace(c call, name string) (decision, bool) {
	if !esLanguage(c.spec.Name) || len(c.named(name)) == 0 {
		return decision{}, false
	}
	t, found, _ := r.typeNamed(c, name)
	if !found || !t.module {
		return decision{}, false
	}
	return c.namespaceFunction(t)
}
