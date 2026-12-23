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

// ruleCategoryOnType is the reason a message bound to a category method
// carries.
const ruleCategoryOnType = "declared in a category on the receiver's class"

// objcCategoryOn binds a message to a class the repository does not define,
// `[NSDictionary mtl_identityPropertyMapWithModel:m]` or `[array
// mtl_arrayByRemovingObject:x]` on an NSArray, to the method a category of the
// repository adds to that class: `@interface NSDictionary (MTLMappingAdditions)`.
// The category's methods are members of the class it extends, and they are
// visible where its header is imported. classMessage says whether the receiver
// is the class itself, which reaches a `+` method, or an instance, which
// reaches a `-` one.
//
// One declaration is the answer: the header's where the file imports one, else
// the file's own. Several categories adding one name to one class are a choice
// the source does not make, and none is bound.
func (c call) objcCategoryOn(typeName string, classMessage bool) (decision, bool) {
	if c.spec.Name != "objc" || typeName == "" {
		return decision{}, false
	}
	var headers, here []registry.SymbolIndexEntry
	for _, s := range c.cands {
		if !isCallableKind(s.Kind) || s.Singleton != classMessage || ownerQual(s) != typeName {
			continue
		}
		switch {
		case s.FileID == c.fr.FileID:
			here = append(here, s)
		case path.Ext(s.FilePath) == ".h" && importsFile(c.imports, s.FilePath):
			headers = append(headers, s)
		}
	}
	group := headers
	if len(group) == 0 {
		group = here
	}
	if len(group) > 1 {
		if p, picked := preferByArity(c.ref, group); picked {
			group = []registry.SymbolIndexEntry{p}
		}
	}
	if len(group) != 1 {
		return decision{}, false
	}
	return bound(candidate{group[0], model.ConfidenceHigh, ruleCategoryOnType + " (" + typeName + ")"}), true
}

// objcDefinitionsOverDeclarations keeps, of an ancestor's members of one name,
// the ones its @implementation defines, where the rest are the same class's
// declarations in a header. A class declared in Base.h and defined in Base.m
// owns `waitCommon` twice, and the two are one method: the definition is what
// an inherited message runs. Owners of more than one class, or with nothing
// defined, are returned as they are.
func objcDefinitionsOverDeclarations(owners []registry.SymbolIndexEntry, names []string) ([]registry.SymbolIndexEntry, []string) {
	var defs []registry.SymbolIndexEntry
	var defNames []string
	for i, o := range owners {
		if ownerQual(o) != ownerQual(owners[0]) {
			return owners, names
		}
		switch path.Ext(o.FilePath) {
		case ".m", ".mm":
			defs = append(defs, o)
			defNames = append(defNames, names[i])
		case ".h":
		default:
			return owners, names
		}
	}
	if len(defs) == 0 {
		return owners, names
	}
	return defs, defNames
}

// ruleSelfProperty is the reason a message to a property of self carries.
const ruleSelfProperty = "declared on the class the property holds"

// objcSelfProperty binds `[self.cache purge]`: a message to the value a
// property of the enclosing class declares it holds, `@property Cache *cache`.
// The property is looked for on the class itself, in any of its @interface
// blocks; one declaration of that name, with a stated class, is the answer.
func (c call) objcSelfProperty(segs []string) (decision, bool) {
	if c.spec.Name != "objc" || len(segs) != 2 || segs[0] != "self" || c.typesNamed == nil {
		return decision{}, false
	}
	owner, ok := c.enclosingType()
	if !ok {
		return decision{}, false
	}
	var prop registry.SymbolIndexEntry
	n := 0
	for _, s := range c.typesNamed(segs[1]) {
		if s.Kind == string(model.KindField) && ownerQual(s) == owner.qual {
			if n == 0 || s.ReturnType != prop.ReturnType {
				n++
			}
			prop = s
		}
	}
	if n != 1 || prop.ReturnType == "" {
		return decision{}, false
	}
	t, ok := c.returnedType(prop)
	if !ok {
		return decision{}, false
	}
	if !t.strong && prop.FileID == c.fr.FileID && importsFile(c.imports, t.filePath) {
		// The property is declared in this file, and the class it states is
		// one this file imports: the compiler knows it from that import.
		t.strong = true
	}
	d, ok := c.bindMember(t, ruleSelfProperty)
	if !ok || d.verdict != verdictBound {
		return decision{}, false
	}
	if d.best.confidence == model.ConfidenceExact {
		d.best.confidence = model.ConfidenceHigh
	}
	d.best.reason += " (self." + segs[1] + ")"
	return d, true
}

// objcOneClass reads the declarations of one Objective-C class as one type: a
// class has an @interface, usually in a header, and an @implementation, and
// both are indexed as the class. Of a group that is one qualified name in
// files of one stem, the @interface in the header stands for it. Anything else
// is returned as it is.
func objcOneClass(group []registry.SymbolIndexEntry) []registry.SymbolIndexEntry {
	if len(group) < 2 {
		return group
	}
	var header []registry.SymbolIndexEntry
	stem := func(p string) string { return strings.TrimSuffix(path.Base(p), path.Ext(p)) }
	for _, g := range group {
		if g.FQN[len(g.FilePath)+1:] != group[0].FQN[len(group[0].FilePath)+1:] || stem(g.FilePath) != stem(group[0].FilePath) {
			return group
		}
		if path.Ext(g.FilePath) == ".h" {
			header = append(header, g)
		}
	}
	if len(header) != 1 {
		return group
	}
	return header
}

// ruleOwnClass is the reason a message to the class a method is written in,
// or to a new instance of it, carries.
const ruleOwnClass = "declared on the class the method is written in"

// objcOwnClass binds `[self.class make]` and `[[self class] make]`, a message to
// the class the method is written in, and `[[self alloc] initWith:x]`, a
// message to a new instance of it: a `+` method of the class for the first, a
// `-` one for the second. What the class does not declare is asked of its
// ancestors.
func (r *Resolver) objcOwnClass(c call, instance bool, stats *Stats) decision {
	t, ok := c.enclosingType()
	if !ok {
		return unresolvedCall
	}
	var kind []registry.SymbolIndexEntry
	for _, s := range c.cands {
		if s.Singleton != instance {
			kind = append(kind, s)
		}
	}
	c.cands = kind
	if d, ok := c.bindMember(t, ruleOwnClass); ok {
		return d
	}
	return r.inherit(c, t, false, unresolvedCall, stats)
}
