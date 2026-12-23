package infer

import (
	"context"
	"path"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
)

// # An ECMAScript barrel that is a file
//
//	// test/a.spec.ts
//	import { isJSON } from '../src/decorator/decorators'
//	// src/decorator/decorators.ts
//	export * from './string/IsJSON'
//
// The import names decorators.ts, which defines no isJSON; resolveMember finds
// nothing in it, and nothing beneath it either, because it is a file and not a
// package directory. A directory's index file was already covered that way
// (`'../src'` and every definition beneath src/); a barrel with any other name
// was not, and every name imported through it fell to the name alone or to
// nothing.
//
// The parser writes a barrel's re-exports as `export` rows (parse.reExportRow):
// `export *` passes every name on, `export { a } from` the listed ones. Here a
// name imported by name from a relative path is followed through those rows,
// each resolved against the directory of the file that wrote it, to
// maxExportDepth barrels deep. It binds when the files reached hold exactly one
// module-level definition of the name, the same test resolveMember applies to
// a package; two re-exported files that both define it are no answer. Only a
// relative import is followed: a bare specifier names a package whose layout is
// read by the rules that already handle packages.

// esBarrelLanguages are the languages whose export rows are read. One map holds
// them all: a .ts file imports a .tsx or .js barrel as readily as its own kind.
var esBarrelLanguages = []string{"typescript", "tsx", "javascript"}

// esLanguage reports a language whose import rows may carry re-exports.
func esLanguage(name string) bool {
	switch name {
	case "typescript", "tsx", "javascript", "vue", "svelte", "astro":
		return true
	}
	return false
}

// withoutReExports drops the export rows from a file's import rows: what a
// file re-exports is not in its own scope.
func withoutReExports(rows []registry.Import) []registry.Import {
	for i, row := range rows {
		if isExportRow(row.Alias) {
			kept := append(make([]registry.Import, 0, len(rows)), rows[:i]...)
			for _, r := range rows[i+1:] {
				if !isExportRow(r.Alias) {
					kept = append(kept, r)
				}
			}
			return kept
		}
	}
	return rows
}

func isExportRow(alias string) bool {
	return alias == exportDirective || strings.HasPrefix(alias, exportDirective+";")
}

// loadESBarrels reads the export rows of every ECMAScript file, once per run.
func (r *Resolver) loadESBarrels(ctx context.Context) {
	if r.esBarrelsLoaded {
		return
	}
	r.esBarrelsLoaded = true
	src, ok := r.candidates.(Directives)
	if !ok {
		return
	}
	for _, lang := range esBarrelLanguages {
		files, err := src.Directives(ctx, lang)
		if err != nil {
			continue
		}
		for k, d := range files {
			if len(d.Exports) == 0 {
				continue
			}
			if r.esBarrels == nil {
				r.esBarrels = map[string]registry.FileDirectives{}
			}
			r.esBarrels[k] = d
			if r.esBarrelsLower == nil {
				r.esBarrelsLower = map[string]string{}
			}
			r.esBarrelsLower[strings.ToLower(k)] = k
		}
	}
}

// esBarrelAt finds the export rows of the file a resolved module path names:
// the file itself, a declaration file of that stem, or the directory's index.
func (r *Resolver) esBarrelAt(module string) (string, registry.FileDirectives, bool) {
	for _, k := range []string{module, module + ".d", module + "/index", module + "/index.d"} {
		if d, ok := r.esBarrels[k]; ok {
			return k, d, true
		}
		// An alias target is lowercased (Layout.ScriptAliasTargets).
		if orig, ok := r.esBarrelsLower[k]; ok {
			return orig, r.esBarrels[orig], true
		}
	}
	return "", registry.FileDirectives{}, false
}

// barrelReach returns the module paths (repository-relative, without
// extension) that a name reaches from the module a relative import names,
// through re-exports that let the name pass. The module itself is not listed.
func (r *Resolver) barrelReach(module, name string) []string {
	var out []string
	seen := map[string]bool{}
	var walk func(module string, depth int)
	walk = func(module string, depth int) {
		key, d, ok := r.esBarrelAt(module)
		if !ok || seen[key] || depth >= maxExportDepth {
			return
		}
		seen[key] = true
		for i, exp := range d.Exports {
			if !strings.HasPrefix(exp, "./") && !strings.HasPrefix(exp, "../") {
				continue
			}
			if i < len(d.ExportFilters) && !parseFilter(d.ExportFilters[i]).allows(name) {
				continue
			}
			next := path.Join(path.Dir(key), trimScriptExtension(exp))
			if strings.HasPrefix(next, "../") {
				continue
			}
			out = append(out, next)
			walk(next, depth+1)
		}
	}
	walk(module, 0)
	return out
}

// barrelReexports is a module's reexports for the module a relative specifier
// resolves to (repository-relative, without extension). Nil when the run has
// no barrels.
func (r *Resolver) barrelReexports(module string) func(name string) map[string]bool {
	if len(r.esBarrels) == 0 || strings.HasPrefix(module, "../") {
		return nil
	}
	if _, _, ok := r.esBarrelAt(module); !ok {
		return nil
	}
	return func(name string) map[string]bool {
		out := map[string]bool{}
		for _, m := range r.barrelReach(module, name) {
			out[strings.ToLower(m)] = true
		}
		return out
	}
}

// reexportedFrom returns the module-level candidates a module's re-exports
// reach, when they are the declarations of one definition. Nil when the module
// follows no re-exports, none is reached, or two files both define the name.
func reexportedFrom(m module, among []registry.SymbolIndexEntry) []registry.SymbolIndexEntry {
	if m.reexports == nil {
		return nil
	}
	reached := map[string]map[string]bool{}
	var group []registry.SymbolIndexEntry
	for _, s := range among {
		if !isModuleLevel(s) {
			continue
		}
		in, ok := reached[s.Name]
		if !ok {
			in = m.reexports(s.Name)
			reached[s.Name] = in
		}
		stem := strings.ToLower(trimScriptExtension(s.FilePath))
		stem = strings.TrimSuffix(stem, ".d")
		if in[stem] || (path.Base(stem) == "index" && in[path.Dir(stem)]) {
			group = append(group, s)
		}
	}
	for _, s := range group[min(1, len(group)):] {
		if s.FileID != group[0].FileID {
			return nil
		}
	}
	return group
}

// aliasReexports is barrelReexports for the targets of an alias: the union of
// what each target's re-exports reach. Nil when no target is a barrel.
func (r *Resolver) aliasReexports(targets []string) func(name string) map[string]bool {
	var each []func(string) map[string]bool
	for _, t := range targets {
		if f := r.barrelReexports(t); f != nil {
			each = append(each, f)
		}
	}
	switch len(each) {
	case 0:
		return nil
	case 1:
		return each[0]
	}
	return func(name string) map[string]bool {
		out := map[string]bool{}
		for _, f := range each {
			for k := range f(name) {
				out[k] = true
			}
		}
		return out
	}
}
