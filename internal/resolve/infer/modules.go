package infer

import (
	"path"
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # Erlang, Clojure, Julia, Haskell, OCaml, F# and Perl: a call reaches a function of a MODULE
//
// Like Elixir's (elixir.go), and for the same reason, none of the rules in this
// package that are about files fit these languages. (Haskell, OCaml, F# and Perl
// were added to the three below; the paragraph after the list says how they
// differ.) `money:zero()` reaches the
// function `zero` of the module that is called `money`; `(d/total x)` reaches
// the `total` of the namespace `d` stands for; `Money.zero()` the `zero` of the
// module `Money`. What the module is called is the question, and what file holds
// it is only how the name is found:
//
//	Erlang    the module is the file's name (the compiler insists: `-module(m)`
//	          lives in m.erl), so a module is a file stem. `-import(m, [f/1])`
//	          brings f/1 in under its own name, and arity is part of a function's
//	          identity: f/1 and f/2 are different functions.
//	Clojure   a namespace is a path: `a.b-c` is a/b_c.clj, .cljc or .cljs under
//	          some source root the code does not state. `:as` binds a qualifier,
//	          `:refer [f]` a name, `:refer :all` and `:use` every public name.
//	Julia     a module is a `module M` block, qualified into every definition's
//	          name by the parser (`Shop.total`; see parse.juliaOwners), because a
//	          file need not be named for the module it holds. `using M` brings
//	          M's exports in, `import M: f` a name, `import M as N` a qualifier,
//	          and `include("x.jl")` makes the definitions of the file named part
//	          of the including module.
//
//	Haskell   `module A.B where` is the file A/B.hs under some source directory
//	          the code does not state, so a module is a file whose path ends with
//	          the module's segments. `import A.B` brings every name in,
//	          `import A.B (f)` the listed ones, `import A.B hiding (f)` all but
//	          those, and `import qualified A.B as C` binds the qualifier `C`; a
//	          qualified name that no import renamed (`A.B.f`) is the module
//	          written in full. Prelude and base are the language's own.
//	OCaml     a file a.ml (or a.mli, its interface) IS the module A, and a
//	          `module M = struct ... end` in a file is a module of its own, whose
//	          definitions are qualified by the parser (`Cart.Inner`, see
//	          parse.ocamlOwners). `open A` and `include A` bring A's names in,
//	          `module X = A` binds a qualifier; the .ml is preferred to the .mli
//	          that declares the same names.
//	F#        a module or namespace is a declaration, not a file: the parser
//	          qualifies each definition by the namespaces and modules around it
//	          (`Shop.Cart.total`, parse.fsharpOwners). `open Shop.Cart` brings its
//	          names in, `module M = Shop.Cart` binds a qualifier, and a qualifier
//	          may be written partially (`Cart.total`) as the language allows. F#
//	          compiles files in the order the project lists them and so a file
//	          sees only the files before it; that order is in the .fsproj, which
//	          is not read, so a name is bound whichever file holds it.
//	Fortran   a module is a declaration, never a file: `module m` ... `end module`
//	          is qualified onto each procedure by the parser (`m.area`,
//	          parse.fortranOwners), and a name is brought in by `use m` (every public
//	          name), `use m, only: f, g` (the listed ones), and by nothing else. A
//	          procedure written in no module is an external one, called by its name from
//	          anywhere in the program. Names do not tell cases apart. A call is bare
//	          (`call f(x)`, `f(x)`): a type-bound `obj%f(x)` is a call on a value.
//	ReScript  OCaml's model with another extension: a file Foo.res (or Foo.resi,
//	          its interface) IS the module Foo, global to the project with no import,
//	          and `module M = { ... }` is a module of its own whose definitions the
//	          parser qualifies (parse.rescriptOwners). `open Foo` and `include Foo`
//	          bring Foo's names in, `module X = Foo.Bar` binds a qualifier, and
//	          `x->f` and `x->Foo.f` are calls of f and Foo.f. It shares ocamlDefines
//	          and preferOCamlImplementation with OCaml, which is why `.resi` is read
//	          as `.mli` there. Js, Belt and the standard library are external.
//	Perl      a package is a declaration too (`package Shop::Cart;` or a block),
//	          qualified onto each sub by the parser (parse.perlOwners).
//	          `use A::B qw(f g)` brings f and g in, a plain `use A::B;` whatever
//	          the module exports, which here is every sub of it; `A::B::f()` and
//	          `A::B->f()` name the package, and `$self->f()` / `__PACKAGE__->f()`
//	          the package the call is written in.
//
// resolveCall hands this file every call made in one of these languages and no
// other, so nothing in it changes what any other language is asked.
//
// What a call reaches, in the order the language asks:
//
//	f(x)      a definition of the module the call is written in (for Erlang and
//	          Clojure, the file; for Julia, the module block around the call, or
//	          the file's own top level when it has none); a function an `include`d
//	          file defines; one an import names or brings in whole; the
//	          language's own (corefunctions.go), which no definition of the
//	          repository replaces except one written in the same file
//	m.f(x)    the function f of the module m names: written in full, or an alias
//	          of a directive, or Erlang's `?MODULE`
//
// A qualified call whose module no file of the repository names (`lists:map`,
// `str/join`, `LinearAlgebra.norm`) leaves the repository. Nothing is bound on a
// name alone: a call that none of this accounts for is unresolved, never a guess.
// modularLanguages are the languages callModular resolves.
var modularLanguages = map[string]bool{
	"erlang": true, "clojure": true, "julia": true,
	"haskell": true, "ocaml": true, "fsharp": true, "perl": true, "fortran": true, "rescript": true,
}

// ownedLanguages are those whose parser writes the module a definition is in
// into its qualified name (`Shop.total`; juliaOwner reads it back), because the
// module is a declaration in a file and not the file itself.
func ownedLanguage(lang string) bool {
	switch lang {
	case "julia", "ocaml", "fsharp", "perl", "fortran", "rescript":
		return true
	}
	return false
}

func (r *Resolver) callModular(c call, _ *Stats) decision {
	facts := c.factsOf()
	dirs := facts.moduleDirectives()
	home := moduleHome(c, facts)

	switch c.ref.ReceiverKind {
	case model.ReceiverBare:
		return r.callModularBare(c, dirs, home)
	case model.ReceiverSelf:
		if t, ok := c.enclosingType(); ok && c.spec.Name == "fsharp" {
			// `member this.Go() = this.Two()`: a member of the type itself. One
			// it inherits is not looked for.
			if d, ok := c.bindMember(t, ruleEnclosingType); ok {
				return d
			}
			return unresolvedCall
		}
		return r.callModularQualified(c, dirs, home)
	case model.ReceiverName, model.ReceiverPath, model.ReceiverScope:
		return r.callModularQualified(c, dirs, home)
	case model.ReceiverSuper:
		if c.spec.Name == "perl" {
			return r.callPerlSuper(c, dirs, home)
		}
	case model.ReceiverValue:
		// ReScript writes a module with a capital and a value without one, and the
		// parser's scope walk calls a module the file declares itself (`module Fmt =
		// Util.Format`) a local name. A capitalised qualifier is a module.
		if c.spec.Name == "rescript" && c.ref.Receiver != "" && c.ref.Receiver[0] >= 'A' && c.ref.Receiver[0] <= 'Z' {
			return r.callModularQualified(c, dirs, home)
		}
	}
	// A call on a value, an expression, a variable module (`Mod:f()`): the
	// module is chosen at run time and nothing here names it.
	return unresolvedCall
}

func (r *Resolver) callModularBare(c call, dirs moduleDirectiveSet, home string) decision {
	lang := c.spec.Name

	var local []registry.SymbolIndexEntry
	for _, s := range c.cands {
		if s.FileID != c.fr.FileID || !moduleLevel(lang, s) {
			continue
		}
		// Julia: a module block is a namespace of its own, and a call in one does
		// not reach what the module around it or the file's top level defines.
		// Perl's package is the same (`package A; ... package B;` in one file
		// are two namespaces). OCaml's and F#'s nested modules see the ones
		// around them, and the file's top level, but not one another.
		if ownedLanguage(lang) && !ownerVisibleFrom(lang, juliaOwner(s), home) {
			continue
		}
		local = append(local, s)
	}
	ownMethodsMiss := lang == "julia" && len(local) > 0 && !anyAllowsCount(c.ref, local)
	if len(local) > 0 && !ownMethodsMiss {
		return pickModular(c, local, "defined in the same module", model.ConfidenceHigh)
	}
	// Julia: the methods of a function are spread over the module's file and
	// the files it includes, all one function. When none of the file's own
	// methods takes the call's positional count, the one that does is looked
	// for in the included files. Further out (a `using`d module's function of
	// the name) is not: a module's own definition shadows it.

	if lang == "fortran" {
		// An internal procedure (after the `contains` of another) is visible in its
		// host, and in the other internal procedures of the host.
		var internal []registry.SymbolIndexEntry
		for _, s := range c.cands {
			owner := juliaOwner(s)
			host, isInternal := strings.CutSuffix(owner, "."+localsSegment)
			if s.FileID != c.fr.FileID || !isInternal || !isCallableKind(s.Kind) {
				continue
			}
			if c.scope == host || strings.HasPrefix(c.scope, host+"."+localsSegment+".") {
				internal = append(internal, s)
			}
		}
		if len(internal) > 0 {
			return pickModular(c, internal, "an internal procedure of the one the call is in", model.ConfidenceHigh)
		}
	}

	if lang == "julia" {
		// What an `include` names is part of the module the statement is written
		// in, and the definitions of a file with no module block of its own are
		// that module's.
		var included []registry.SymbolIndexEntry
		for _, inc := range dirs.includes {
			if c.factsOf().juliaModuleAt(inc.line) != home {
				continue
			}
			for _, s := range c.cands {
				if s.FilePath == inc.path && juliaOwner(s) == "" && moduleLevel(lang, s) {
					included = append(included, s)
				}
			}
		}
		if len(included) > 0 {
			return pickModular(c, included, "defined in a file this one includes", model.ConfidenceHigh)
		}
		if ownMethodsMiss {
			return unresolvedCall
		}
	}

	if lang == "perl" && c.spec.isCoreFunction(c.ref.Name) {
		// `print`, `push` and `join` are the language's, and a module's sub of one
		// of those names (a `use`d module's `join`) is called as `A::join(...)`.
		return externalCall
	}

	// A submodule sees everything the submodule or module it extends declares,
	// what is private there included, before what it imports itself.
	for _, host := range dirs.hosts {
		var inHost []registry.SymbolIndexEntry
		for _, s := range c.cands {
			if moduleLevel(lang, s) && strings.EqualFold(strings.TrimSuffix(juliaOwner(s), "."+parse.FortranPrivateSegment), host) {
				inHost = append(inHost, s)
			}
		}
		if len(inHost) > 0 {
			return pickModular(c, inHost, "declared by the module this submodule extends", model.ConfidenceHigh)
		}
	}

	var imported []registry.SymbolIndexEntry
	ref := c.ref
	if lang == "fortran" {
		// The names a `use` lists are lower case: the language does not tell cases apart.
		ref.Name = strings.ToLower(ref.Name)
	}
	for _, d := range dirs.imports {
		among := c.cands
		if there, ok := d.renamed[ref.Name]; ok {
			among = c.definitionsNamed(there)
		} else if !d.brings(ref) {
			continue
		}
		for _, s := range among {
			if moduleDefines(lang, s, d.module) && moduleLevel(lang, s) {
				imported = append(imported, s)
			}
		}
	}
	if len(imported) > 0 {
		return pickModular(c, imported, "imported from the module that defines it", model.ConfidenceHigh)
	}

	if c.spec.isCoreFunction(c.ref.Name) {
		return externalCall
	}

	if lang == "haskell" {
		// A module an import names passes on, by its export list, functions it
		// does not define (`module Shop (module Shop.Cart, slug) where`).
		// Two routes to one definition are one answer.
		var passed []registry.SymbolIndexEntry
		seen := map[int64]bool{}
		for _, d := range dirs.imports {
			if !d.brings(ref) {
				continue
			}
			for _, s := range r.haskellReexported(c, d.module, 0, map[string]bool{}) {
				if !seen[s.ID] {
					seen[s.ID] = true
					passed = append(passed, s)
				}
			}
		}
		if len(passed) > 0 {
			return pickModular(c, passed, "re-exported by the module it imports", model.ConfidenceHigh)
		}
	}

	if lang == "fortran" {
		// An external procedure, written outside every module, is linked by its name
		// from any file. Nothing in the call says the file is the one meant (an array
		// element reads as a call too), so the one procedure of that name is a guess.
		var external []registry.SymbolIndexEntry
		for _, s := range c.cands {
			if s.FileID != c.fr.FileID && juliaOwner(s) == "" && moduleLevel(lang, s) {
				external = append(external, s)
			}
		}
		if len(external) > 0 {
			return pickModular(c, external, "an external procedure, linked by its name", model.ConfidenceLow)
		}
	}
	return unresolvedCall
}

func (r *Resolver) callModularQualified(c call, dirs moduleDirectiveSet, home string) decision {
	lang := c.spec.Name
	target := moduleQualifier(c, dirs, home)
	if target == "" {
		return unresolvedCall
	}
	var inModule []registry.SymbolIndexEntry
	for _, s := range c.cands {
		if moduleDefines(lang, s, target) && moduleLevel(lang, s) {
			inModule = append(inModule, s)
		}
	}
	if len(inModule) > 0 {
		if lang == "rescript" {
			inModule = ownModule(c, inModule, target, home)
		}
		return pickModular(c, inModule, "qualified by the module that defines it ("+target+")", model.ConfidenceHigh)
	}
	if lang == "perl" && c.ref.ReceiverKind == model.ReceiverSelf {
		// A method the package inherits: `$self->f()` where f is the parent's.
		return r.callPerlSuper(c, dirs, home)
	}
	if c.spec.hasExternalRoot(receiverSegments(target)) {
		return externalCall
	}
	if r.layout.Known() && !r.moduleExists(lang, target) {
		// No file of the repository is that module: a dependency's.
		return externalCall
	}
	return unresolvedCall
}

// definitionsNamed is every callable of a name the call does not spell.
func (c call) definitionsNamed(name string) []registry.SymbolIndexEntry {
	if c.typesNamed == nil {
		return nil
	}
	var out []registry.SymbolIndexEntry
	for _, s := range c.typesNamed(name) {
		if isCallableKind(s.Kind) && languageOfCandidate(s) == c.spec.Name {
			out = append(out, s)
		}
	}
	return out
}

// ownModule narrows the functions a qualifier names to the ones of a module this
// file declares, the nearest around the call: `Helper.go()` is the file's own
// `module Helper` before a Helper in any other file. Failing that, a path written
// from the file down (`A.Helper.go()`) is that file's.
func ownModule(c call, among []registry.SymbolIndexEntry, target, home string) []registry.SymbolIndexEntry {
	for around := home; ; {
		want := target
		if around != "" {
			want = around + "." + target
		}
		var own []registry.SymbolIndexEntry
		for _, s := range among {
			if s.FileID == c.fr.FileID && juliaOwner(s) == want {
				own = append(own, s)
			}
		}
		if len(own) > 0 {
			return own
		}
		if around == "" {
			break
		}
		i := strings.LastIndexByte(around, '.')
		around = around[:max(i, 0)]
	}
	var whole []registry.SymbolIndexEntry
	for _, s := range among {
		if strings.Join(ocamlModulePath(s), ".") == target {
			whole = append(whole, s)
		}
	}
	if len(whole) > 0 {
		return whole
	}
	return among
}

// moduleExists reports whether some indexed file could be the named module. A
// Julia module is a block and not a file, so nothing can be said of it.
func (r *Resolver) moduleExists(lang, module string) bool {
	switch lang {
	case "erlang":
		return r.layout.HasStem(module)
	case "clojure":
		segs := strings.Split(module, ".")
		return r.layout.HasStem(strings.ReplaceAll(segs[len(segs)-1], "-", "_"))
	case "haskell", "ocaml", "rescript":
		segs := strings.Split(module, ".")
		return r.layout.HasStem(segs[len(segs)-1])
	case "perl":
		segs := strings.Split(module, "::")
		return r.layout.HasStem(segs[len(segs)-1])
	case "d":
		// A module is a file, written by its path (parse.dImport).
		return r.layout.HasStem(path.Base(module))
	}
	return true
}

// anyAllowsCount reports whether some candidate can take the call's argument
// count; true when the count is not known.
func anyAllowsCount(ref registry.Reference, among []registry.SymbolIndexEntry) bool {
	if !ref.ArgCount.Known() {
		return true
	}
	for _, s := range among {
		if s.ParamCount.Allows(ref.ArgCount.Count()) {
			return true
		}
	}
	return false
}

// pickModular chooses among the functions of one module that share a name. An
// argument count that a declaration contradicts rules it out (Erlang's f/1 is
// not f/2); one answer is what the call reaches; several that the count does
// not tell apart are overloads, clauses or methods of one name, and the module
// is right and the choice is a guess, which is recorded as one.
func pickModular(c call, among []registry.SymbolIndexEntry, reason string, confidence model.Confidence) decision {
	var fits []registry.SymbolIndexEntry
	for _, s := range among {
		if c.spec.Name == "clojure" && !clojureLoads(c.fr.Path, s.FilePath) {
			continue
		}
		if c.ref.ArgCount.Known() && !s.ParamCount.Allows(c.ref.ArgCount.Count()) {
			continue
		}
		fits = append(fits, s)
	}
	if len(fits) == 0 {
		return unresolvedCall
	}
	if c.spec.Name == "ocaml" || c.spec.Name == "rescript" {
		fits = preferOCamlImplementation(fits)
	}
	// A function before a method of the same name: Clojure's `defmulti` is the
	// callable and its `defmethod`s are what it dispatches to.
	var callables []registry.SymbolIndexEntry
	for _, s := range fits {
		if s.Kind == string(model.KindFunction) {
			callables = append(callables, s)
		}
	}
	if len(callables) > 0 {
		fits = callables
	}
	files := map[int64]struct{}{}
	for _, s := range fits {
		files[s.FileID] = struct{}{}
	}
	if len(files) > 1 {
		return ambiguousCall
	}
	if len(fits) == 1 {
		return bound(candidate{fits[0], confidence, reason})
	}
	sortCandidates(fits)
	if s, ok := preferByArity(c.ref, fits); ok {
		return bound(candidate{s, confidence, reason + "; argument count selects the arity"})
	}
	return bound(candidate{fits[0], model.ConfidenceLow, reason + " (several definitions of the name)"})
}

// haskellReexported is the definitions of the called name that a Haskell module
// passes on through its export list: from a module the list names whole (`module
// C.D`, which passes on what the module imports from C.D), or, for a function the
// list names itself, from the modules the module imports. A module that passes on
// a module that passes on is followed, to maxExportDepth. A module with no export
// list passes on nothing but its own definitions, which the caller has already
// looked for.
func (r *Resolver) haskellReexported(c call, module string, depth int, visited map[string]bool) []registry.SymbolIndexEntry {
	exports, imports := r.reachGraphs["haskell"], r.importGraphs["haskell"]
	if exports == nil || depth >= maxExportDepth || visited[module] {
		return nil
	}
	visited[module] = true
	d, ok := exports.lookup(strings.ReplaceAll(module, ".", "/"))
	if !ok {
		return nil
	}
	definedIn := func(m string) []registry.SymbolIndexEntry {
		var out []registry.SymbolIndexEntry
		for _, s := range c.cands {
			if moduleDefines("haskell", s, m) && moduleLevel("haskell", s) {
				out = append(out, s)
			}
		}
		if len(out) == 0 {
			out = r.haskellReexported(c, m, depth+1, visited)
		}
		return out
	}
	var out []registry.SymbolIndexEntry
	for i, exp := range d.Exports {
		filter := ""
		if i < len(d.ExportFilters) {
			filter = d.ExportFilters[i]
		}
		if exp != module {
			out = append(out, definedIn(exp)...)
			continue
		}
		if !parseFilter(filter).allows(c.ref.Name) || imports == nil {
			continue
		}
		from, _ := imports.lookup(strings.ReplaceAll(module, ".", "/"))
		for _, imp := range from.Exports {
			if imp != module {
				out = append(out, definedIn(imp)...)
			}
		}
	}
	return out
}

// moduleLevel reports whether a candidate is a definition a module's callers
// reach: a function (or a type, which Julia constructs by calling) that is no
// member of a type and is not local to another function. In Julia the module is
// in the qualified name (`Shop.total`), so "module level" is relative to that.
func moduleLevel(lang string, c registry.SymbolIndexEntry) bool {
	if !isCallableKind(c.Kind) && c.Kind != string(model.KindClass) {
		return false
	}
	if languageOfCandidate(c) != lang {
		return false
	}
	if ownedLanguage(lang) {
		qual, ok := qualOf(c)
		if lang == "fortran" && strings.Contains(qual, parse.FortranInterfaceSegment) {
			// The interface of an external procedure declares it and defines nothing.
			return false
		}
		return ok && !strings.Contains(qual, localsSegment)
	}
	return isModuleLevel(c)
}

// juliaOwner is the module a definition is in: its qualified name less the file
// and its own name. "" for a definition at a file's top level.
func juliaOwner(c registry.SymbolIndexEntry) string {
	qual, ok := qualOf(c)
	if !ok || !strings.HasSuffix(qual, c.Name) {
		return ""
	}
	head := qual[:len(qual)-len(c.Name)]
	return strings.TrimSuffix(head, ".")
}

// moduleDefines reports whether a candidate is defined in the named module.
func moduleDefines(lang string, s registry.SymbolIndexEntry, module string) bool {
	switch lang {
	case "erlang":
		return fileBaseName(s.FilePath) == module
	case "clojure":
		return clojureNamespaceFile(s.FilePath, module)
	case "julia", "fsharp":
		owner := juliaOwner(s)
		// `Money` names `Shop.Money` as well as a top-level `Money`: a module
		// written in a file is reached by the name its callers write, which is
		// relative to where they are.
		return owner != "" && (owner == module || strings.HasSuffix(owner, "."+module))
	case "haskell":
		return pathNamesModule(s.FilePath, module, ".", ".hs", ".lhs", ".hsc")
	case "ocaml", "rescript":
		return ocamlDefines(s, module)
	case "perl":
		owner := juliaOwner(s)
		return owner == module || (owner == "" && module == "main")
	case "fortran":
		owner := juliaOwner(s)
		return owner != "" && strings.EqualFold(owner, module)
	}
	return false
}

// pathNamesModule reports whether a file is the module a dotted name denotes:
// the name's segments are the last segments of the path, extension dropped,
// under a source directory the code does not state.
func pathNamesModule(filePath, module, sep string, exts ...string) bool {
	ext := path.Ext(filePath)
	known := false
	for _, e := range exts {
		known = known || e == ext
	}
	if !known {
		return false
	}
	have := strings.Split(strings.TrimSuffix(filePath, ext), "/")
	want := strings.Split(module, sep)
	if len(have) < len(want) {
		return false
	}
	tail := have[len(have)-len(want):]
	for i := range want {
		if tail[i] != want[i] {
			return false
		}
	}
	return true
}

// ocamlModulePath is the modules a definition is inside, outermost first: the
// module its file is (a.ml and a.mli are both `A`), then the `module M = struct`
// blocks around it.
func ocamlModulePath(s registry.SymbolIndexEntry) []string {
	stem := fileBaseName(s.FilePath)
	if stem == "" {
		return nil
	}
	segs := []string{strings.ToUpper(stem[:1]) + stem[1:]}
	if owner := juliaOwner(s); owner != "" {
		segs = append(segs, strings.Split(owner, ".")...)
	}
	return segs
}

// ocamlDefines reports whether a definition is in the named module: the module
// is written in full, or by its last segments (`Inner.f` for `Cart.Inner.f`), or
// behind the name of a dune library that wraps it (`Shop.Cart.f` for the
// `Cart` of the `shop` library), whose name no file carries.
func ocamlDefines(s registry.SymbolIndexEntry, module string) bool {
	have := ocamlModulePath(s)
	if len(have) == 0 {
		return false
	}
	want := strings.Split(module, ".")
	for skip := 0; skip < len(want); skip++ {
		tail := want[skip:]
		if len(have) < len(tail) {
			continue
		}
		ok := true
		for i := range tail {
			if have[len(have)-len(tail)+i] != tail[i] {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// ownerVisibleFrom reports whether a definition whose module is owner can be
// called by its bare name from code in the module home.
func ownerVisibleFrom(lang, owner, home string) bool {
	switch lang {
	case "ocaml", "fsharp", "rescript":
		// The file's top level, the module the call is in, and the ones around it.
		return owner == "" || owner == home || strings.HasPrefix(home, owner+".")
	case "fortran":
		// An external procedure of the file is in scope everywhere in it; a unit's own
		// procedures are, to the code of the unit (a module, a program, a submodule).
		return owner == "" || strings.EqualFold(strings.TrimSuffix(owner, "."+parse.FortranPrivateSegment), home)
	}
	return owner == home
}

// clojureNamespaceFile reports whether a path is the file of a namespace: the
// namespace's segments, dashes written as underscores, are the path's last
// segments, in a file Clojure loads.
func clojureNamespaceFile(filePath, ns string) bool {
	ext := path.Ext(filePath)
	switch ext {
	case ".clj", ".cljc", ".cljs", ".bb":
	default:
		return false
	}
	have := strings.Split(strings.TrimSuffix(filePath, ext), "/")
	want := strings.Split(strings.ReplaceAll(ns, "-", "_"), ".")
	if len(have) < len(want) {
		return false
	}
	tail := have[len(have)-len(want):]
	for i := range want {
		if tail[i] != want[i] {
			return false
		}
	}
	return true
}

// clojureLoads reports whether a file of one dialect loads a namespace written
// in another's: a .clj file loads .clj and .cljc, a .cljs file .cljs and .cljc,
// and a .cljc file either. A namespace kept in both (`store.clj` and
// `store.cljs`) is one namespace per platform, not an ambiguity.
func clojureLoads(callerPath, filePath string) bool {
	caller, file := path.Ext(callerPath), path.Ext(filePath)
	if caller == ".cljc" || file == ".cljc" || caller == file {
		return true
	}
	return caller != ".cljs" && file != ".cljs"
}

// moduleHome is the module the call is written in, where the language names
// one the call can be told by: Erlang's module is the file's, and Julia's is the
// innermost `module` block around the call ("" at a file's top level).
func moduleHome(c call, facts *fileFacts) string {
	switch c.spec.Name {
	case "erlang":
		return fileBaseName(c.fr.Path)
	case "julia", "ocaml", "fsharp", "fortran", "rescript":
		return facts.juliaModuleAt(c.ref.Line)
	case "perl":
		return facts.perlPackageAt(c.ref.Line)
	}
	return ""
}

// perlPackageIn is the package in force at a line of a Perl file: the block of
// a `package NAME { }` that holds it, or else the last `package NAME;` before
// it. "" is `main`, the package of code written before any.
func perlPackageIn(_ registry.FileRefs, packages []registry.EnclosingSymbol, line int) string {
	home := ""
	for _, s := range packages {
		if s.StartLine > line {
			break
		}
		if s.EndLine > s.StartLine && line > s.EndLine {
			continue
		}
		home = s.Name
	}
	return home
}

// juliaModuleIn is the innermost `module` block around a line of a file, by its
// qualified name ("" at the file's top level).
func juliaModuleIn(fr registry.FileRefs, packages []registry.EnclosingSymbol, line int) string {
	home := ""
	for _, s := range packages {
		if s.StartLine > line {
			break
		}
		end := s.EndLine
		if end == 0 {
			end = s.StartLine
		}
		if line <= end && s.Kind == string(model.KindPackage) {
			home, _ = strings.CutPrefix(s.FQN, fr.Path+":")
		}
	}
	return home
}

// moduleQualifier is the module a call's qualifier names, in full: an alias
// expanded, `?MODULE` replaced by the module the call is written in. "" when the
// qualifier names none.
func moduleQualifier(c call, dirs moduleDirectiveSet, home string) string {
	written := c.ref.Receiver
	if written == "?MODULE" {
		return home
	}
	if c.spec.Name == "perl" && (c.ref.ReceiverKind == model.ReceiverSelf || written == "__PACKAGE__") {
		// `$self->f()`, `$class->f()` and `__PACKAGE__->f()`: the package the call
		// is written in (an object of a subclass is the one thing this misses).
		if home == "" {
			return "main"
		}
		return home
	}
	sep := "."
	if c.spec.Name == "perl" {
		sep = "::"
	}
	head, rest, _ := strings.Cut(written, sep)
	if full, ok := dirs.aliases[head]; ok {
		if rest == "" {
			return full
		}
		return full + sep + rest
	}
	return written
}

// moduleDirectiveSet is a file's directives, read from its import rows.
type moduleDirectiveSet struct {
	aliases  map[string]string
	parents  []string // Perl: the packages `use parent` / `use base` name
	hosts    []string // Fortran: what a submodule extends, the nearest first
	imports  []moduleImported
	includes []moduleInclude
}

// moduleInclude is a file a Julia file includes, and the line the statement is on.
type moduleInclude struct {
	path string
	line int
}

// moduleImported is a module whose functions are in scope under their own names:
// all of them, or only those listed.
type moduleImported struct {
	module string
	all    bool
	names  map[string]bool // "f", and "f/2" where the language writes the arity

	// renamed is what the module calls a name brought in under another one
	// (Fortran's `use m, only: here => there`).
	renamed map[string]string

	// hidden is what `import A hiding (f)` leaves out of a module brought in whole.
	hidden map[string]bool
}

// arityMark keys a name the list wrote with an arity (Erlang's `f/2`), so that
// the list names that arity and no other.
const arityMark = "#arity:"

// brings reports whether the import puts the called function in scope.
func (m moduleImported) brings(ref registry.Reference) bool {
	if m.all {
		return !m.hidden[ref.Name]
	}
	if m.names[arityMark+ref.Name] {
		return !ref.ArgCount.Known() || m.names[ref.Name+"/"+strconv.Itoa(ref.ArgCount.Count())]
	}
	return m.names[ref.Name]
}

func moduleDirectivesOf(imports []registry.Import) moduleDirectiveSet {
	var set moduleDirectiveSet
	for _, imp := range imports {
		for _, part := range strings.Split(imp.Alias, parse.ModuleDirectiveSeparator) {
			switch {
			case part == parse.ModuleParent:
				set.parents = append(set.parents, imp.Path)
			case part == parse.ModuleHostPrefix+"1":
				set.hosts = append([]string{imp.Path}, set.hosts...)
			case part == parse.ModuleHostPrefix+"2":
				set.hosts = append(set.hosts, imp.Path)
			case part == parse.ModuleInclude:
				set.includes = append(set.includes, moduleInclude{imp.Path, imp.Line})
			case strings.HasPrefix(part, parse.ModuleAliasPrefix):
				if set.aliases == nil {
					set.aliases = map[string]string{}
				}
				local := strings.TrimPrefix(part, parse.ModuleAliasPrefix)
				if _, dup := set.aliases[local]; !dup {
					set.aliases[local] = imp.Path
				}
			case part == parse.ModuleImportAll:
				set.imports = append(set.imports, moduleImported{module: imp.Path, all: true})
			case strings.HasPrefix(part, parse.ModuleHidingPrefix):
				hidden := map[string]bool{}
				for _, n := range strings.Split(strings.TrimPrefix(part, parse.ModuleHidingPrefix), ",") {
					hidden[n] = true
				}
				set.imports = append(set.imports, moduleImported{module: imp.Path, all: true, hidden: hidden})
			case strings.HasPrefix(part, parse.ModuleImportPrefix):
				names := map[string]bool{}
				var renamed map[string]string
				for _, n := range strings.Split(strings.TrimPrefix(part, parse.ModuleImportPrefix), ",") {
					if local, there, ok := strings.Cut(n, parse.ModuleRenameSeparator); ok {
						if renamed == nil {
							renamed = map[string]string{}
						}
						renamed[local] = there
						continue
					}
					names[n] = true
					if name, _, ok := strings.Cut(n, "/"); ok {
						names[arityMark+name] = true
					}
				}
				set.imports = append(set.imports, moduleImported{module: imp.Path, names: names, renamed: renamed})
			}
		}
	}
	return set
}

// preferOCamlImplementation drops what an interface (.mli) declares when the
// implementation (.ml) of the same module defines the name too: `val f` and
// `let f` are one function, and the one that has a body is the one meant. An
// interface alone, where the repository holds no implementation, stays.
func preferOCamlImplementation(in []registry.SymbolIndexEntry) []registry.SymbolIndexEntry {
	var impl []registry.SymbolIndexEntry
	for _, s := range in {
		if ext := path.Ext(s.FilePath); ext != ".mli" && ext != ".resi" {
			impl = append(impl, s)
		}
	}
	if len(impl) == 0 {
		return in
	}
	return impl
}

// callPerlSuper binds `$class->SUPER::new(...)`: the sub of that name in the
// first package the one it is written in inherits from, as a `use parent` or
// `use base` of the file names it.
func (r *Resolver) callPerlSuper(c call, dirs moduleDirectiveSet, home string) decision {
	var among []registry.SymbolIndexEntry
	for _, parent := range dirs.parents {
		for _, s := range c.cands {
			if moduleDefines("perl", s, parent) && moduleLevel("perl", s) {
				among = append(among, s)
			}
		}
		if len(among) > 0 {
			break
		}
	}
	if len(among) == 0 {
		return unresolvedCall
	}
	return pickModular(c, among, "defined by the package this one inherits from", model.ConfidenceHigh)
}
