package infer

import (
	"path"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # Rust: a bare call to a name a `use` brought in
//
// `use crate::core::utils::{resolved_command, tool_exists};` and then
// `resolved_command("git")`: the import names the function and the module that
// defines it, and the module is a file whose place under the crate's src
// directory follows from the path. Before the parser wrote a row for each leaf
// of a list (parse/lang_rust_uses.go) the call had no evidence and was left to
// the weakest rules, which bound a neighbour of the same name at medium
// ("same directory, but the language requires an import") or nothing.
//
// A module `a::b` is the file `<src>/a/b.rs` or `<src>/a/b/mod.rs`, where
// <src> is the crate's source root: the directory called src nearest the top of
// the caller's path. `crate::` starts at the root, `self::` at the module the
// caller's file is, `super::` at its parent, and a path that starts with
// anything else is read as a child of the caller's module (the 2018 edition) or
// as rooted at the crate (the 2015 one). A path that cannot be placed — a
// `tests/` file, another crate of the workspace — binds nothing here.
//
// Three kinds of row bring a name in:
//
//	use m::f;            the leaf `f` of module m
//	use m::f as g;       `g` is f of module m (a member row, renamed)
//	use m::*;            every public name of module m
//
// The first two name the item, and are bound at high when the module's file
// defines it. A glob names the module only, and binds when exactly one of the
// globbed modules defines the name.

// rustSrc splits a Rust file's path into the crate's source root and the
// module the file is, as segments below that root.
func rustSrc(filePath string) (root string, module []string, ok bool) {
	segs := strings.Split(filePath, "/")
	if len(segs) < 2 {
		return "", nil, false
	}
	dirs, file := segs[:len(segs)-1], segs[len(segs)-1]
	src := -1
	for i, d := range dirs {
		if d == "src" {
			src = i
			break
		}
	}
	if src < 0 || !strings.HasSuffix(file, ".rs") {
		return "", nil, false
	}
	stem := strings.TrimSuffix(file, ".rs")
	module = append(module, dirs[src+1:]...)
	switch {
	case stem == "mod":
	case (stem == "lib" || stem == "main") && len(module) == 0:
	default:
		module = append(module, stem)
	}
	return strings.Join(dirs[:src+1], "/"), module, true
}

// rustModuleFiles lists the files the module `segs`, counted from the source
// root, can be: its own file and its mod.rs.
func rustModuleFiles(root string, segs []string) []string {
	if len(segs) == 0 {
		return []string{root + "/lib.rs", root + "/main.rs"}
	}
	dir := path.Join(append([]string{root}, segs...)...)
	return []string{dir + ".rs", dir + "/mod.rs"}
}

// rustPlace turns the module part of a path into the places it can be, each a
// list of segments from the source root. `crate::` starts at the root; any
// other head is a child of the caller's module and, for a `use`, also read from
// the root, as the 2015 edition did. `self::` and `super::` are not placed: an
// inline `mod tests { use super::*; }` makes the caller's module something the
// file's path does not say. Nil when the path cannot be placed.
func rustPlace(caller []string, mod []string, fromRoot bool) [][]string {
	if len(mod) == 0 {
		return nil
	}
	switch mod[0] {
	case "crate":
		return [][]string{append([]string{}, mod[1:]...)}
	case "self", "super", "Self":
		return nil
	}
	out := [][]string{append(append([]string{}, caller...), mod...)}
	if fromRoot && len(caller) > 0 {
		out = append(out, append([]string{}, mod...))
	}
	return out
}

// rustRelativePlace rewrites a module path that starts with `self` or `super`
// as one from the crate root, for a `use` at the top level of the caller's
// file, where the two are the file's own module and its parent. Nil for any
// other path, and for one that climbs past the root.
func rustRelativePlace(caller, mod []string) []string {
	if len(mod) == 0 || mod[0] != "self" && mod[0] != "super" {
		return nil
	}
	at := caller
	if mod[0] == "self" {
		mod = mod[1:]
	}
	for len(mod) > 0 && mod[0] == "super" {
		if len(at) == 0 {
			return nil
		}
		at, mod = at[:len(at)-1], mod[1:]
	}
	return append(append([]string{"crate"}, at...), mod...)
}

// rustOnlyOfCrate reports whether the caller's crate defines name at the top
// of exactly one module. A `use crate::T;` whose path does not define T goes
// through a re-export, and there is only that one definition it can reach.
func (r *Resolver) rustOnlyOfCrate(c call, name string) bool {
	root, _, ok := rustSrc(c.fr.Path)
	n := 0
	for _, s := range c.symbols[name] {
		if isModuleLevel(s) && strings.HasPrefix(s.FilePath, root+"/") {
			n++
		}
	}
	return ok && n == 1
}

// rustFilesOf is the set of files any of the places can be.
func rustFilesOf(root string, places [][]string) map[string]bool {
	files := map[string]bool{}
	for _, p := range places {
		for _, f := range rustModuleFiles(root, p) {
			files[f] = true
		}
	}
	return files
}

// rustImportedBare binds a bare call to the definition a `use` of its name
// points at.
func (r *Resolver) rustImportedBare(c call, reach []registry.SymbolIndexEntry) (decision, bool) {
	if c.spec.Name != "rust" || len(c.imports.imports) == 0 {
		return decision{}, false
	}
	root, caller, ok := rustSrc(c.fr.Path)
	name := c.ref.Name

	// The entries that are the module of a member row (a rename), not a leaf of
	// their own.
	memberEntry := map[int]bool{}
	for _, idx := range c.imports.members {
		for _, i := range idx {
			memberEntry[i] = true
		}
	}

	// find collects the definitions of `want` in the modules a path can name.
	find := func(mod []string, want string, among []registry.SymbolIndexEntry) (found []registry.SymbolIndexEntry, placed bool) {
		if !ok {
			return nil, false
		}
		places := rustPlace(caller, mod, true)
		if len(places) == 0 {
			return nil, false
		}
		files := rustFilesOf(root, places)
		for f := range files {
			if r.layout.HasRustFile(f) {
				placed = true
			}
		}
		for _, s := range among {
			if s.Name == want && isModuleLevel(s) && files[s.FilePath] {
				found = append(found, s)
			}
		}
		return found, placed
	}
	bind := func(group []registry.SymbolIndexEntry, rule string) (decision, bool) {
		if len(group) == 0 {
			return decision{}, false
		}
		if cand, ok := callableFirst(c, group, rule); ok {
			return bound(cand), true
		}
		return ambiguousCall, true
	}

	// A rename: `use a::f as g;` and the call `g()`.
	if ren, isRenamed := c.imports.renamed[name]; isRenamed {
		mod := strings.Split(c.imports.imports[ren.entry].raw, "::")
		if c.spec.hasExternalRoot(mod) {
			return externalCall, true
		}
		found, _ := find(mod, ren.exported, c.symbols[ren.exported])
		return bind(found, ruleImportedByName)
	}

	var globs [][]string
	explicit := false
	for i, e := range c.imports.imports {
		if memberEntry[i] || e.alias != "" || !strings.Contains(e.raw, "::") {
			continue
		}
		segs := strings.Split(e.raw, "::")
		last, mod := segs[len(segs)-1], segs[:len(segs)-1]
		if last == "*" {
			globs = append(globs, mod)
			continue
		}
		if last != name {
			continue
		}
		explicit = true
		if c.spec.hasExternalRoot(mod) {
			return externalCall, true
		}
		found, placed := find(mod, name, reach)
		if up := rustRelativePlace(caller, mod); up != nil && !e.scoped {
			// `use super::f;` at the top of the file. Only what it finds
			// counts: a module that re-exports f is left to the other rules,
			// as such a path always was.
			found, _ = find(up, name, reach)
		}
		if d, ok := bind(found, ruleImportedByName); ok {
			return d, true
		}
		if placed {
			// The module is in this crate and does not define the name: it
			// re-exports it, and what a neighbour of the same name is says
			// nothing about what the call reaches.
			return unresolvedCall, true
		}
	}
	if explicit || len(globs) == 0 {
		return decision{}, false
	}

	// A glob brings in every name of the module, and binds when exactly one of
	// the globbed modules defines the name.
	var group []registry.SymbolIndexEntry
	for _, mod := range globs {
		if c.spec.hasExternalRoot(mod) {
			continue
		}
		found, _ := find(mod, name, reach)
		group = append(group, found...)
	}
	if len(group) == 0 {
		return decision{}, false
	}
	return bind(group, ruleImportedByName+" (glob)")
}

// rustScopedCall binds `a::b::f()` to the free function `f` of the module
// `a::b`, where the path says which file that is: from the crate root
// (`crate::a::b`), from the caller's module (`core::utils::f()` beside
// `mod core;`), or through a `use` that names the module or one of its
// ancestors (`use crate::core::utils;` then `utils::f()`).
//
// Before this a path that began with `core`, `std` or `alloc` was external
// whatever the crate declares, and a module reached by an import was matched by
// the file's stem alone. Nothing is claimed when the module's file is not one
// the repository has, or does not define the name: the other rules go on.
func (r *Resolver) rustScopedCall(c call, segs []string) (decision, bool) {
	if c.spec.Name != "rust" || len(segs) == 0 {
		return decision{}, false
	}
	root, caller, ok := rustSrc(c.fr.Path)
	if !ok {
		return decision{}, false
	}
	try := func(mod []string) (decision, bool) {
		places := rustPlace(caller, mod, false)
		if len(places) == 0 {
			return decision{}, false
		}
		files := rustFilesOf(root, places)
		var found []registry.SymbolIndexEntry
		for _, s := range c.cands {
			if isModuleLevel(s) && files[s.FilePath] {
				found = append(found, s)
			}
		}
		if len(found) == 0 {
			return decision{}, false
		}
		if cand, ok := callableFirst(c, found, ruleQualifiedFile); ok {
			return bound(cand), true
		}
		return ambiguousCall, true
	}
	if d, ok := try(segs); ok {
		return d, true
	}
	// The head names a module a `use` brought in.
	memberEntry := map[int]bool{}
	for _, idx := range c.imports.members {
		for _, j := range idx {
			memberEntry[j] = true
		}
	}
	for i, e := range c.imports.imports {
		if memberEntry[i] || e.alias != "" || !strings.Contains(e.raw, "::") {
			continue
		}
		parts := strings.Split(e.raw, "::")
		if parts[len(parts)-1] != segs[0] {
			continue
		}
		return try(append(append([]string{}, parts...), segs[1:]...))
	}
	return decision{}, false
}

// rustCrateOf is rustSrc for a file of a crate, and for a program beside the
// crate (`examples/`, `tests/`, `benches/`), which is a crate of its own that
// reaches the library through the library's name. outside is true for the
// second, whose module is the root and whose `use` paths start at the crate
// name instead of `crate`.
func (r *Resolver) rustCrateOf(filePath string) (root string, module []string, outside, ok bool) {
	if root, module, ok := rustSrc(filePath); ok {
		return root, module, false, true
	}
	segs := strings.Split(filePath, "/")
	for i := len(segs) - 2; i >= 0; i-- {
		switch segs[i] {
		case "examples", "tests", "benches":
			root = path.Join(append(append([]string{}, segs[:i]...), "src")...)
			if r.layout.HasRustFile(root + "/lib.rs") {
				return root, nil, true, true
			}
			return "", nil, false, false
		}
	}
	return "", nil, false, false
}

// rustUsedTypes are the types called name that a `use` of the file places:
// `use crate::config::Settings;` names the Settings of <src>/config.rs or
// <src>/config/mod.rs, and no other. From a program beside the crate the path
// starts at the crate's name (`use ledger_kit::config::Settings;`); a head
// that a manifest declares as a dependency is that crate, not this one.
func (r *Resolver) rustUsedTypes(c call, name string, types []registry.SymbolIndexEntry) (used []registry.SymbolIndexEntry, strong bool) {
	if c.spec.Name != "rust" || len(c.imports.imports) == 0 {
		return nil, false
	}
	root, caller, outside, ok := r.rustCrateOf(c.fr.Path)
	if !ok {
		return nil, false
	}
	var out []registry.SymbolIndexEntry
	inCrate := false
	for _, e := range c.imports.imports {
		if e.alias != "" || !strings.Contains(e.raw, "::") {
			continue
		}
		segs := strings.Split(e.raw, "::")
		if segs[len(segs)-1] != name {
			continue
		}
		mod := segs[:len(segs)-1]
		if len(mod) == 0 || c.spec.hasExternalRoot(mod) {
			continue
		}
		if outside {
			head := mod[0]
			if head == "crate" || head == "self" || head == "super" ||
				r.layout.DeclaresDependency(head) || r.layout.DeclaresDependency(strings.ReplaceAll(head, "_", "-")) ||
				r.rustSiblingModule(c.fr.Path, head) {
				continue
			}
			mod = append([]string{"crate"}, mod[1:]...)
		} else if mod[0] == "crate" {
			inCrate = true
		}
		files := rustFilesOf(root, rustPlace(caller, mod, true))
		for f := range files {
			if r.layout.HasRustFile(f) {
				// A module of this crate: a path to another crate places
				// no file of this one.
				inCrate = true
			}
		}
		for _, s := range types {
			if files[s.FilePath] {
				out = append(out, s)
			}
		}
	}
	if len(out) > 0 || !inCrate {
		return out, true
	}
	// The path is this crate's and its module does not define the name: the
	// module re-exports it (`pub use config::Settings;` in lib.rs, then
	// `use crate::Settings;`). The index does not follow the re-export, but
	// it is a type of this crate: when the crate declares one of the name,
	// that is it, and a type of the name outside the crate is not.
	var crate []registry.SymbolIndexEntry
	for _, s := range types {
		if strings.HasPrefix(s.FilePath, root+"/") {
			crate = append(crate, s)
		}
	}
	if len(crate) == 1 {
		return crate, false
	}
	return nil, false
}

// rustSiblingModule reports whether a program beside the crate has a module
// of this name next to the file: `use settings::Settings;` in a demo's
// config/mod.rs names the demo's config/settings.rs, not the library.
func (r *Resolver) rustSiblingModule(filePath, head string) bool {
	dir := path.Dir(filePath)
	return r.layout.HasRustFile(path.Join(dir, head+".rs")) || r.layout.HasRustFile(path.Join(dir, head, "mod.rs"))
}

// rustPathTypeCall binds `crate::config::Settings::load()`, and the same
// through `self::`, `super::`, a child module, a module a `use` brought in, or
// (from an example, test or bench) the library's crate name: the path before
// the type says which file declares it, so the call is on that type and not on
// whichever type of the name is first or unique elsewhere. A path whose module
// is in this crate and does not declare the type re-exports it, and the
// crate's one type of the name stands for it, as for a `use`
// (rustUsedTypes). ok is false when the path places no file of this
// repository, and the other rules go on.
func (r *Resolver) rustPathTypeCall(c call, segs []string, stats *Stats) (decision, bool) {
	if c.spec.Name != "rust" || len(segs) < 2 {
		return decision{}, false
	}
	name := segs[len(segs)-1]
	if !capitalised(name) {
		return decision{}, false
	}
	root, caller, outside, ok := r.rustCrateOf(c.fr.Path)
	if !ok {
		return decision{}, false
	}
	mod := append([]string{}, segs[:len(segs)-1]...)
	var places [][]string
	switch head := mod[0]; {
	case outside:
		if head == "crate" || head == "self" || head == "super" || c.spec.hasExternalRoot(mod) ||
			r.layout.DeclaresDependency(head) || r.layout.DeclaresDependency(strings.ReplaceAll(head, "_", "-")) ||
			r.rustSiblingModule(c.fr.Path, head) {
			return decision{}, false
		}
		places = [][]string{append([]string{}, mod[1:]...)}
	case head == "self":
		places = [][]string{append(append([]string{}, caller...), mod[1:]...)}
	case head == "super":
		// `super::super::a::T`: one level up for each.
		up, rest := caller, mod
		for len(rest) > 0 && rest[0] == "super" {
			if len(up) == 0 {
				return decision{}, false
			}
			up, rest = up[:len(up)-1], rest[1:]
		}
		places = [][]string{append(append([]string{}, up...), rest...)}
	case c.spec.hasExternalRoot(mod):
		return decision{}, false
	default:
		places = rustPlace(caller, mod, false)
		// The head is a module a `use` brought in: `use crate::config;`
		// then `config::Settings::load()`.
		for _, e := range c.imports.imports {
			if e.alias != "" || !strings.Contains(e.raw, "::") {
				continue
			}
			parts := strings.Split(e.raw, "::")
			if parts[len(parts)-1] == head && parts[0] == "crate" {
				places = append(places, append(append([]string{}, parts[1:]...), mod[1:]...))
			}
		}
	}
	files := rustFilesOf(root, places)
	placed := false
	for f := range files {
		if r.layout.HasRustFile(f) {
			placed = true
		}
	}
	if !placed {
		return decision{}, false
	}
	var declared, crate []registry.SymbolIndexEntry
	for _, s := range c.symbols[name] {
		if !isTypeKind(s.Kind) || !c.spec.canBind(s, model.EdgeReferences) {
			continue
		}
		if files[s.FilePath] {
			declared = append(declared, s)
		}
		if strings.HasPrefix(s.FilePath, root+"/") {
			crate = append(crate, s)
		}
	}
	group, strong := declared, true
	if len(group) == 0 {
		group, strong = crate, false
	}
	if len(group) != 1 {
		return decision{}, false
	}
	s := group[0]
	qual, _ := strings.CutPrefix(s.FQN, s.FilePath+":")
	t := typeRef{name: name, fileID: s.FileID, filePath: s.FilePath, qual: qual, strong: strong}
	if d, ok := c.bindMember(t, ruleStatedType); ok {
		return d, true
	}
	return r.inherit(c, t, false, unresolvedCall, stats), true
}

// rustExternalType reports the crate a Rust file's `use` brings a type called
// name in from, when that crate is not this repository: the standard library
// (`std`, `core`, `alloc`), or a dependency a manifest declares that is not a
// crate of the workspace (a directory of that name with its own manifest). A
// path that starts at `crate`, `self` or `super`, or that places a module of
// this crate, is this repository's.
func (c call) rustExternalType(name string) (string, bool) {
	if c.spec.Name != "rust" {
		return "", false
	}
	l := c.imports.layout
	for _, e := range c.imports.imports {
		if e.alias != "" || !strings.Contains(e.raw, "::") {
			continue
		}
		segs := strings.Split(e.raw, "::")
		if segs[len(segs)-1] != name || len(segs) < 2 {
			continue
		}
		head := segs[0]
		switch head {
		case "crate", "self", "super", "Self":
			continue
		}
		if root, caller, ok := rustSrc(c.fr.Path); ok {
			placed := false
			for f := range rustFilesOf(root, rustPlace(caller, segs[:len(segs)-1], false)) {
				if l.HasRustFile(f) {
					placed = true
				}
			}
			if placed {
				continue
			}
		}
		dashed := strings.ReplaceAll(head, "_", "-")
		if c.spec.hasExternalRoot(segs) {
			return head, true
		}
		if (l.DeclaresDependency(head) || l.DeclaresDependency(dashed)) && !l.HasProjectDirNamed(head) && !l.HasProjectDirNamed(dashed) {
			return head, true
		}
	}
	return "", false
}
