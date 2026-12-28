package infer

import (
	"path"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # A type written under another name
//
//	use App\Support\Money as M;          new M, M::zero(), function f(M $m)
//	using Store = Data.Sql.Repo;         Store.Make(), void Run(Store s)
//	import two.{Repo => R2}              r: R2, new R2, extends R2
//	use crate::two::Repo as R2;          R2::new(), fn f(r: R2)
//	type Repo = db.Repo                  func f(r Repo)
//
// The first four are the file's own statement of what a name means, and no
// type that happens to be called M, Store or R2 somewhere else is meant by it.
// So the import is followed first, and where it leads to no type of the
// repository the name is no type of the repository either.
//
// The last is a declaration: the alias is a type of its own name, found as any
// type is, and stands for the type its declaration names, read from where the
// alias is declared (internal/parse/returns.go, aliasTarget). Members are the
// target's. An alias whose target is not identified stays itself, and binds
// nothing.

// renamedType is what an import that renames a type says a name is.
type renamedType struct {
	t     typeRef
	entry registry.SymbolIndexEntry
	found bool
	// external is true where the import names a package that is not in the
	// repository.
	external bool
}

// importRenames identifies the type an import of the file binds a name to
// under another name. ok is false when no import renames anything to it.
func (r *Resolver) importRenames(c call, name string) (renamedType, bool) {
	if len(c.imports.imports) == 0 || name == "" {
		return renamedType{}, false
	}
	if ren, ok := c.imports.renamed[name]; ok && followsRenamedMember(c.spec.Name) {
		return r.renamedMember(c, ren), true
	}
	switch c.spec.Name {
	case "php", "c_sharp", "kotlin", "scala":
	default:
		return renamedType{}, false
	}
	for _, e := range c.imports.imports {
		if e.alias != name || lastRawSegment(e.raw) == name {
			// `import a.Repo as Repo` renames nothing.
			continue
		}
		var types []registry.SymbolIndexEntry
		for _, s := range c.named(lastRawSegment(e.raw)) {
			if isTypeKind(s.Kind) && s.Kind != string(model.KindPackage) && c.spec.canBind(s, model.EdgeReferences) {
				types = append(types, s)
			}
		}
		if c.spec.Name == "php" {
			t, found, _ := r.phpQualifiedType(c, `\`+strings.ReplaceAll(e.raw, ".", `\`))
			ren := renamedType{t: t, found: found}
			for _, s := range types {
				if s.FQN == t.filePath+":"+t.qual {
					ren.entry = s
				}
			}
			return ren, true
		}
		pkg := strings.Split(e.raw, ".")
		pkg = pkg[:len(pkg)-1]
		if c.spec.hasExternalRoot(pkg) {
			return renamedType{external: true}, true
		}
		if c.spec.Name == "c_sharp" {
			types = c.inNamespace(strings.Join(pkg, "."), types)
		} else {
			types = inPackageDir(pkg, types)
		}
		return renamedTo(c.spec, types), true
	}
	return renamedType{}, false
}

// named is the definitions of a name, read from the index when the file does
// not write it.
func (c call) named(name string) []registry.SymbolIndexEntry {
	if c.typesNamed != nil {
		return c.typesNamed(name)
	}
	return c.symbols[name]
}

// followsRenamedMember reports whether renamedMember reads the imports of a
// language. The renames of any other (Zig, Fortran) are left to its own rules.
func followsRenamedMember(language string) bool {
	return language == "rust" || language == "python" || esLanguage(language)
}

// renamedMember is importRenames for a language whose import row says which
// member of a module is renamed (`import { Repo as R2 } from "./two"`,
// `use crate::two::Repo as R2`).
func (r *Resolver) renamedMember(c call, ren renamedImport) renamedType {
	var types []registry.SymbolIndexEntry
	for _, s := range c.named(ren.exported) {
		if isTypeKind(s.Kind) && s.Kind != string(model.KindPackage) && c.spec.canBind(s, model.EdgeReferences) {
			types = append(types, s)
		}
	}
	raw := c.imports.imports[ren.entry].raw
	if c.spec.Name == "rust" {
		mod := strings.Split(raw, "::")
		if c.spec.hasExternalRoot(mod) {
			return renamedType{external: true}
		}
		// As an import of the name itself is placed (rustUsedTypes).
		as := c
		as.imports.imports = []importEntry{{raw: raw + "::" + ren.exported, colons: colonPath(raw + "::" + ren.exported)}}
		used, _ := r.rustUsedTypes(as, ren.exported, types)
		return renamedTo(c.spec, used)
	}
	m := r.moduleOf(c.spec, c.fr.Path, raw)
	if m.where == presenceExternal {
		return renamedType{external: true}
	}
	return renamedTo(c.spec, typesOfModule(m, types))
}

func renamedTo(spec LanguageSpec, types []registry.SymbolIndexEntry) renamedType {
	entry, found := oneType(spec, types)
	if !found {
		return renamedType{}
	}
	return renamedType{t: strongRef(entry), entry: entry, found: true}
}

// strongRef is a type entry as an identified type.
func strongRef(s registry.SymbolIndexEntry) typeRef {
	qual, _ := strings.CutPrefix(s.FQN, s.FilePath+":")
	return typeRef{name: s.Name, fileID: s.FileID, filePath: s.FilePath, qual: qual, strong: true, module: s.Kind == string(model.KindPackage)}
}

// typeByImport binds a written type, or a name in a supertype clause, that the
// file imports: under another name in any language above, and under its own in
// an ECMAScript module, where the specifier names the file or the barrel it
// comes from. ok is false when the file's imports do not say which type it is.
func (r *Resolver) typeByImport(c call) (d decision, ok bool) {
	if c.ref.Receiver != "" {
		return decision{}, false
	}
	for _, s := range c.cands {
		if s.FileID == c.fr.FileID && isTypeKind(s.Kind) && visibleFrom(c.scope, s) {
			return decision{}, false
		}
	}
	if ren, ok := r.importRenames(c, c.ref.Name); ok {
		switch {
		case ren.external:
			return externalCall, true
		case ren.found && ren.entry.ID != 0:
			return bound(candidate{ren.entry, model.ConfidenceHigh, ruleRenamedImport}), true
		}
		return unresolvedCall, true
	}
	m, ok := r.scriptMemberModule(c, c.ref.Name)
	if !ok {
		return decision{}, false
	}
	if m.where == presenceExternal && !ambient(c.cands) {
		return externalCall, true
	}
	var types []registry.SymbolIndexEntry
	for _, s := range c.cands {
		if isTypeKind(s.Kind) && s.Kind != string(model.KindPackage) {
			types = append(types, s)
		}
	}
	s, ok := oneType(c.spec, typesOfModule(m, types))
	if !ok {
		return decision{}, false
	}
	rule := ruleImportedByName
	if m.contains == nil || !m.contains(s) {
		rule = ruleReExported
	}
	return bound(candidate{s, model.ConfidenceHigh, rule}), true
}

// scriptMemberModule is the module an ECMAScript file imports a name from.
func (r *Resolver) scriptMemberModule(c call, name string) (module, bool) {
	if !esLanguage(c.spec.Name) || len(c.imports.members[name]) == 0 {
		return module{}, false
	}
	m, member, ok := r.scriptQualifier(c.fr, c.imports, name)
	return m, ok && member
}

// scriptImportedType is the type an ECMAScript file imports under its own
// name. external is true where its module is not in the repository. Neither is
// true where no import names it or the module does not say which it is.
func (r *Resolver) scriptImportedType(c call, name string, types []registry.SymbolIndexEntry) (t typeRef, ok, external bool) {
	m, imported := r.scriptMemberModule(c, name)
	if !imported {
		return typeRef{}, false, false
	}
	if m.where == presenceExternal {
		return typeRef{}, false, !ambient(types)
	}
	s, ok := oneType(c.spec, typesOfModule(m, types))
	if !ok {
		return typeRef{}, false, false
	}
	return strongRef(s), true, false
}

// ambient reports whether a declaration file of the repository is among the
// types: `declare module "web-tree-sitter" { export class Parser }` describes a
// package that is itself elsewhere.
func ambient(types []registry.SymbolIndexEntry) bool {
	for _, s := range types {
		if strings.HasSuffix(s.FilePath, ".d.ts") {
			return true
		}
	}
	return false
}

// typesOfModule keeps the types a module gives under their name: the ones its
// own file declares, else the ones it re-exports, else the ones the files
// beneath a package's index declare.
func typesOfModule(m module, types []registry.SymbolIndexEntry) []registry.SymbolIndexEntry {
	var own, beneath, top []registry.SymbolIndexEntry
	for _, s := range types {
		if !isModuleLevel(s) {
			continue
		}
		top = append(top, s)
		switch {
		case m.contains != nil && m.contains(s):
			own = append(own, s)
		case m.beneath != nil && m.beneath(s):
			beneath = append(beneath, s)
		}
	}
	if len(own) > 0 {
		return own
	}
	if group := reexportedFrom(m, top); len(group) > 0 {
		return group
	}
	return beneath
}

// inPackageDir keeps the top-level types a directory ending with the package's
// segments holds.
func inPackageDir(pkg []string, types []registry.SymbolIndexEntry) []registry.SymbolIndexEntry {
	want := make([]string, len(pkg))
	for i, p := range pkg {
		want[i] = strings.ToLower(p)
	}
	var out []registry.SymbolIndexEntry
	for _, s := range types {
		if len(want) > 0 && isModuleLevel(s) && commonSuffixLen(want, pathSegments(path.Dir(s.FilePath))) == len(want) {
			out = append(out, s)
		}
	}
	return out
}

// inNamespace keeps the top-level definitions of files that declare the
// namespace. Of a file that declares several, a definition is in the one whose
// declaration is the last before it, which the first definition of its name
// after the declaration is.
func (c call) inNamespace(namespace string, among []registry.SymbolIndexEntry) []registry.SymbolIndexEntry {
	declared := map[int64]int{}
	for _, s := range c.named(namespace) {
		if s.Kind == string(model.KindPackage) && s.Language == c.spec.Name {
			if line, ok := declared[s.FileID]; !ok || s.Line < line {
				declared[s.FileID] = s.Line
			}
		}
	}
	first := map[int64]registry.SymbolIndexEntry{}
	var order []int64
	for _, s := range among {
		line, ok := declared[s.FileID]
		if !ok || !isModuleLevel(s) || s.Line < line {
			continue
		}
		got, seen := first[s.FileID]
		if !seen {
			order = append(order, s.FileID)
		}
		if !seen || s.Line < got.Line {
			first[s.FileID] = s
		}
	}
	out := make([]registry.SymbolIndexEntry, 0, len(order))
	for _, id := range order {
		out = append(out, first[id])
	}
	return out
}

// oneType is the type a group of same-named declarations is, when they are
// one: a single declaration, or parts of one type in one directory (a C#
// partial class). An alias declaration counts as the type it declares.
func oneType(spec LanguageSpec, group []registry.SymbolIndexEntry) (registry.SymbolIndexEntry, bool) {
	if len(group) == 0 {
		return registry.SymbolIndexEntry{}, false
	}
	first := group[0]
	for _, s := range group[1:] {
		if s.FQN != first.FQN && (spec.Name != "c_sharp" || path.Dir(s.FilePath) != path.Dir(first.FilePath)) {
			return registry.SymbolIndexEntry{}, false
		}
		if declaredBefore(s, first) {
			first = s
		}
	}
	return first, true
}

// aliasFollowed are the languages whose type aliases are followed to the type
// they stand for as the name is identified. Kotlin's are followed as a member
// is looked for (kotlinext.go), because an extension function may be declared
// on the alias.
var aliasFollowed = map[string]bool{"go": true, "typescript": true, "tsx": true, "rust": true, "swift": true, "scala": true}

// followAlias is throughAlias, with the alias kept as the name the source wrote.
func (r *Resolver) followAlias(c call, t typeRef) (typeRef, bool) {
	target, ok := r.throughAlias(c, t)
	if ok {
		target.aliasPath, target.aliasQual, target.aliasFileID = t.filePath, t.qual, t.fileID
	}
	return target, ok
}

// membersThroughAlias is membersOf, with the members declared under the alias
// the type was written as: `impl OwnedDFA { .. }` for `type OwnedDFA = DFA<..>`.
// The nearer declaration wins, and the alias's when both are as near.
func (c call) membersThroughAlias(t typeRef) (group []registry.SymbolIndexEntry, rank int) {
	group, rank = membersOf(c.spec, t, c.cands)
	if t.aliasQual == "" {
		return group, rank
	}
	if c.spec.Name == "rust" && rank > 0 {
		group = c.notOfNamesake(t, group)
	}
	alias := typeRef{name: lastQualSegment(t.aliasQual), fileID: t.aliasFileID, filePath: t.aliasPath, qual: t.aliasQual}
	if own, at := membersOf(c.spec, alias, c.cands); len(own) > 0 && (len(group) == 0 || at <= rank) {
		return own, at
	}
	return group, rank
}

// notOfNamesake drops the members written in a file that defines another type
// of the name: an impl there is that type's (dfa/dense.rs and dfa/onepass.rs
// each define a DFA).
func (c call) notOfNamesake(t typeRef, group []registry.SymbolIndexEntry) []registry.SymbolIndexEntry {
	if len(group) == 0 {
		return group
	}
	other := map[int64]bool{}
	for _, s := range c.named(t.name) {
		if isTypeKind(s.Kind) && s.FileID != t.fileID && s.FQN == s.FilePath+":"+t.qual {
			other[s.FileID] = true
		}
	}
	var kept []registry.SymbolIndexEntry
	for _, s := range group {
		if !other[s.FileID] {
			kept = append(kept, s)
		}
	}
	return kept
}

// cutLast is strings.Cut around the last separator.
func cutLast(s, sep string) (before, after string, found bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

// throughAlias is the type a type alias stands for, or false when t is no
// alias or its target is not identified. The target is what the name means
// where the alias is declared. That is known in full when the alias is in the
// calling file; from another file it is a type of the alias's own file or
// package, else the one its qualifier names, else the only one there is.
func (r *Resolver) throughAlias(c call, t typeRef) (typeRef, bool) {
	if c.aliasHops >= maxAliasHops {
		return typeRef{}, false
	}
	if owner, _, nested := cutLast(t.qual, "."); nested && (c.spec.Name == "rust" || c.class != owner && !strings.HasPrefix(c.class, owner+".")) {
		// An alias declared inside a type is in scope by its bare name only in
		// that type, and Rust's associated types not even there: `S: Service`
		// names the trait, whatever `type Service = ...` an impl states.
		return typeRef{}, false
	}
	var alias registry.SymbolIndexEntry
	for _, s := range c.named(t.name) {
		if s.FileID != t.fileID || s.Kind != string(model.KindTypeAlias) || !aliasFollowed[s.Language] || s.FQN != t.filePath+":"+t.qual {
			continue
		}
		if alias.ID != 0 && alias.ReturnType != s.ReturnType {
			// One name declared for each platform or feature: which of the
			// types it is depends on the build.
			return typeRef{}, false
		}
		alias = s
	}
	segs := receiverSegments(alias.ReturnType)
	if len(segs) == 0 {
		return typeRef{}, false
	}
	name, qualifier := segs[len(segs)-1], segs[:len(segs)-1]
	c.aliasHops++
	if alias.FileID == c.fr.FileID && len(qualifier) == 0 {
		if name == t.name {
			return typeRef{}, false
		}
		c.named(name)
		target, ok, _ := r.typeNamed(c, name)
		target.strong = target.strong && t.strong
		return target, ok
	}

	var inFile, inPackage, all []registry.SymbolIndexEntry
	pkg := c.spec.packageOf(alias.FilePath)
	for _, s := range c.named(name) {
		if !isTypeKind(s.Kind) || s.Kind == string(model.KindPackage) || s.ID == alias.ID || !c.spec.canBind(s, model.EdgeReferences) {
			continue
		}
		all = append(all, s)
		switch {
		case s.FileID == alias.FileID:
			inFile = append(inFile, s)
		case c.spec.packageOf(s.FilePath) == pkg:
			inPackage = append(inPackage, s)
		}
	}
	strong := true
	var group []registry.SymbolIndexEntry
	switch {
	case len(qualifier) > 0:
		group, strong = r.qualifiedTarget(c, alias, qualifier, all)
	case len(inFile) > 0:
		group = inFile
	case len(inPackage) > 0 && !c.spec.TypesNeedImport && (c.spec.PackageIsDirectory || len(c.spec.ModuleDirs) > 0):
		group = inPackage
	default:
		group, strong = all, false
	}
	entry, ok := oneType(c.spec, group)
	if !ok {
		return typeRef{}, false
	}
	target := strongRef(entry)
	target.strong = strong && t.strong
	if next, ok := r.throughAlias(c, target); ok {
		return next, true
	}
	return target, true
}

// qualifiedTarget keeps the types the qualifier of an alias's target names:
// `db.Repo` in the package the alias's file imports as db, `two::Repo` in the
// module two. strong is false when the qualifier only fits the type's place.
func (r *Resolver) qualifiedTarget(c call, alias registry.SymbolIndexEntry, qualifier []string, types []registry.SymbolIndexEntry) (kept []registry.SymbolIndexEntry, strong bool) {
	if alias.FileID == c.fr.FileID {
		var m module
		ok := false
		switch {
		case c.spec.Name == "go":
			m, ok = r.goModule(c.imports, qualifier[0])
		case esLanguage(c.spec.Name):
			m, _, ok = r.scriptQualifier(c.fr, c.imports, qualifier[0])
		}
		if ok {
			if m.where == presenceExternal || m.contains == nil || len(qualifier) != 1 {
				return nil, false
			}
			return typesOfModule(module{contains: m.contains, reexports: m.reexports}, types), true
		}
	}
	if c.spec.hasExternalRoot(qualifier) {
		return nil, false
	}
	for _, s := range types {
		if supertypeQualifierFits(qualifier, s) {
			kept = append(kept, s)
		}
	}
	return kept, len(kept) == 1
}
