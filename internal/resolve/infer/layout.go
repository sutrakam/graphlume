package infer

import (
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
)

// Layout is what resolution knows about the repository as a whole: which
// directories hold indexed files, which file names exist, and which packages
// its manifests declare as dependencies.
//
// It exists to answer one question the candidate set cannot: when a call is
// qualified by an import and no candidate lives in that import, is that because
// the package is OUTSIDE the repository, or because it is inside and the name
// simply was not extracted? The first is recorded as external. The second is
// an ordinary unresolved reference, and stamping it external would be a claim
// about the program that nothing supports.
//
// Built once per run from two bounded reads, and never consulted through SQL:
// resolution stays a pure function of what it is handed. A nil *Layout answers
// "unknown" to everything, which is the state every caller was in before it
// existed — nothing is recorded external, and nothing else changes.
type Layout struct {
	// dirs holds each directory with an indexed file, as its lowercased
	// segments joined by '/'. The root directory is "".
	dirs map[string]struct{}

	// reversed holds the same directories with their segments reversed, each
	// terminated by '/', sorted. A directory ENDING with given segments is then
	// a prefix search, which is what an import path asks: `a.b` names whatever
	// directory ends `a/b`, under any source root.
	reversed []string

	// dirNames is every directory's own name, and stems the name without its
	// extension of every file that can be a module (HoldsNoModule).
	dirNames map[string]struct{}
	stems    map[string]struct{}

	// initDirs holds the directories that contain a package marker file — a
	// Python `__init__.py`. An absolute import cannot name a module from
	// INSIDE such a directory: `import json` is the top-level `json`, never
	// `flask/json`, because `flask` is itself a package.
	initDirs map[string]struct{}

	// moduleRoots holds the directories that contain a Go module file. A Go
	// import path is a module path followed by a directory RELATIVE TO THE
	// MODULE'S ROOT, which is the repository's root only when the repository
	// is one module.
	moduleRoots map[string]struct{}

	// projectRoots holds the directories that contain a subproject manifest
	// (e.g. package.json, go.mod, pyproject.toml, Cargo.toml, pom.xml, composer.json).
	// Used in polyglot repositories and parent folders to partition candidate
	// searches so unrelated subprojects do not contaminate each other.
	projectRoots map[string]struct{}

	// deps are the dependencies the repository's manifests declare.
	deps map[string]struct{}

	// depDirs maps a dependency (lowercased) to the directories of the
	// manifests that declare it, where the run supplied them. See
	// SetDependencyManifests.
	depDirs map[string][]string

	// ownPackages maps the name of each package the repository declares for
	// itself (an R DESCRIPTION's Package: field) to the directories that
	// declare it, in path order. See OwnPackageDirs.
	ownPackages map[string][]string

	// rustFiles holds the path of every indexed Rust file as written, for the
	// module a `use` path names (rustuse.go).
	rustFiles map[string]struct{}

	// scriptAliases are the import aliases the repository's tsconfig files and
	// workspaces define. See SetScriptAliases.
	scriptAliases []ScriptAlias

	// psr4 are the Composer namespace maps of the repository. See SetPSR4.
	psr4 []PSR4Mapping
}

// ScriptAlias is one import alias of a JavaScript or TypeScript project: a
// tsconfig `paths` entry or a workspace package's name.
type ScriptAlias struct {
	// Project is the directory the alias applies beneath, repository-relative
	// ("" is the whole repository).
	Project string
	// Pattern is the specifier pattern, exact or with one "*".
	Pattern string
	// Targets are repository-relative paths; one ending "/*" takes the
	// pattern's wildcard.
	Targets []string
}

// SetScriptAliases records the aliases the repository defines. It is read
// before resolution starts and not changed after.
func (l *Layout) SetScriptAliases(aliases []ScriptAlias) {
	if l == nil {
		return
	}
	l.scriptAliases = aliases
}

// ScriptAliasTargets returns the repository paths a specifier names through an
// alias the importing file's project defines, lowercased with the script
// extension removed, or nil when no alias matches. The deepest project wins,
// and within it the pattern with the longest prefix, as the TypeScript
// compiler picks.
func (l *Layout) ScriptAliasTargets(fromPath, specifier string) []string {
	if l == nil || len(l.scriptAliases) == 0 {
		return nil
	}
	bestDepth, bestPrefix := -1, -1
	var best []string
	for _, a := range l.scriptAliases {
		depth := 0
		if a.Project != "" {
			if !strings.HasPrefix(fromPath, a.Project+"/") {
				continue
			}
			depth = strings.Count(a.Project, "/") + 1
		}
		var wild string
		prefix := len(a.Pattern)
		if star := strings.IndexByte(a.Pattern, '*'); star >= 0 {
			pre, post := a.Pattern[:star], a.Pattern[star+1:]
			if len(specifier) < len(pre)+len(post) || !strings.HasPrefix(specifier, pre) || !strings.HasSuffix(specifier, post) {
				continue
			}
			wild = specifier[len(pre) : len(specifier)-len(post)]
			prefix = len(pre)
		} else if specifier != a.Pattern {
			continue
		}
		if depth < bestDepth || (depth == bestDepth && prefix <= bestPrefix) {
			continue
		}
		bestDepth, bestPrefix = depth, prefix
		best = best[:0:0]
		for _, t := range a.Targets {
			best = append(best, strings.ToLower(trimScriptExtension(strings.Replace(t, "*", wild, 1))))
		}
	}
	return best
}

// SetOwnPackages records the packages the repository declares for itself. It
// is read before resolution starts and not changed after.
func (l *Layout) SetOwnPackages(pkgs []registry.OwnPackage) {
	if l == nil || len(pkgs) == 0 {
		return
	}
	l.ownPackages = make(map[string][]string, len(pkgs))
	for _, p := range pkgs {
		l.ownPackages[p.Name] = append(l.ownPackages[p.Name], p.Dir)
	}
}

// OwnPackageDirs returns the directories that declare a package of this name
// for the repository itself, or nil when the name is any other package: the
// language's own, a dependency, or one nothing here declares. Case matters, as
// it does to R.
func (l *Layout) OwnPackageDirs(name string) []string {
	if l == nil {
		return nil
	}
	return l.ownPackages[name]
}

// packageMarkers are the file names that make a directory a package whose
// name is the directory's.
var packageMarkers = map[string]bool{"__init__.py": true, "__init__.pyi": true}

// projectMarkers are manifest files that mark the root of a project or subproject
// in monorepos and polyglot parent folders.
var projectMarkers = map[string]bool{
	"package.json":          true,
	"tsconfig.json":         true,
	"deno.json":             true,
	"deno.jsonc":            true,
	"go.mod":                true,
	"go.work":               true,
	"pyproject.toml":        true,
	"requirements.txt":      true,
	"setup.py":              true,
	"setup.cfg":             true,
	"Pipfile":               true,
	"pom.xml":               true,
	"build.gradle":          true,
	"build.gradle.kts":      true,
	"Cargo.toml":            true,
	"composer.json":         true,
	"Gemfile":               true,
	"Package.swift":         true,
	"pubspec.yaml":          true,
	"mix.exs":               true,
	"rebar.config":          true,
	"compile_commands.json": true,
	"CMakeLists.txt":        true,
	"meson.build":           true,
}

// secondaryMarkers configure a folder without declaring a project: a
// tsconfig.json for tests, a requirements.txt for building the docs.
var secondaryMarkers = map[string]bool{"tsconfig.json": true, "requirements.txt": true}

// conventionalSubfolders are the folders inside a project that such a marker
// configures rather than founds.
var conventionalSubfolders = map[string]bool{
	"src": true, "test": true, "tests": true, "__tests__": true, "spec": true,
	"doc": true, "docs": true, "example": true, "examples": true, "scripts": true,
}

// secondaryMarkerInSubfolder reports whether a marker only configures a
// conventional folder of an enclosing project. Counting it as a project root
// split one project in two, and a test lost the code it exercises as a
// candidate.
func secondaryMarkerInSubfolder(base, dir string) bool {
	return secondaryMarkers[base] && conventionalSubfolders[path.Base(dir)]
}

// proseAndData are the extensions of files no language here imports as a
// module: a note called react.md does not make `react` a module of this
// repository, nor does redis.yaml make `redis` one. JSON is not among them,
// since a script can import it.
var proseAndData = map[string]bool{
	".md": true, ".markdown": true, ".rst": true, ".adoc": true, ".txt": true, ".log": true,
	".csv": true, ".tsv": true, ".yaml": true, ".yml": true, ".toml": true, ".ini": true,
}

// HoldsNoModule reports whether a file, by its path, cannot be what an import
// or a qualifier names. Its directory still counts: a folder whose code is not
// indexed may hold nothing else that is.
func HoldsNoModule(p string) bool { return proseAndData[strings.ToLower(path.Ext(p))] }

// NewLayout builds a Layout from every indexed file's path and every declared
// dependency's name.
func NewLayout(filePaths, dependencies []string) *Layout {
	l := &Layout{
		dirs:         make(map[string]struct{}, len(filePaths)/4+1),
		dirNames:     make(map[string]struct{}, len(filePaths)/4+1),
		stems:        make(map[string]struct{}, len(filePaths)/2+1),
		initDirs:     make(map[string]struct{}, 16),
		moduleRoots:  make(map[string]struct{}, 4),
		projectRoots: make(map[string]struct{}, 8),
		deps:         make(map[string]struct{}, len(dependencies)),
		rustFiles:    make(map[string]struct{}),
	}
	// Secondary markers in conventional subfolders, decided once every
	// primary root is known: they count only when no project encloses them.
	var deferred []string
	for _, p := range filePaths {
		dir := path.Dir(p)
		segs := dirSegments(dir)
		key := strings.Join(segs, "/")
		base := path.Base(p)
		if packageMarkers[base] {
			l.initDirs[key] = struct{}{}
		}
		if base == "go.mod" {
			l.moduleRoots[key] = struct{}{}
		}
		if projectMarkers[base] || strings.HasSuffix(base, ".csproj") || strings.HasSuffix(base, ".sln") {
			if key != "" {
				if secondaryMarkerInSubfolder(base, key) {
					deferred = append(deferred, key)
				} else {
					l.projectRoots[key] = struct{}{}
				}
			}
		}
		if !HoldsNoModule(base) {
			l.stems[strings.ToLower(strings.TrimSuffix(base, path.Ext(base)))] = struct{}{}
		}
		if strings.HasSuffix(base, ".rs") {
			l.rustFiles[p] = struct{}{}
		}
		if _, seen := l.dirs[key]; seen {
			continue
		}
		// Every ancestor of a directory holding a file is a directory too.
		for n := len(segs); n >= 0; n-- {
			k := strings.Join(segs[:n], "/")
			if _, seen := l.dirs[k]; seen {
				break
			}
			l.dirs[k] = struct{}{}
			if n > 0 {
				l.dirNames[segs[n-1]] = struct{}{}
			}
		}
	}
	l.reversed = make([]string, 0, len(l.dirs))
	for k := range l.dirs {
		if k == "" {
			continue
		}
		l.reversed = append(l.reversed, reverseKey(strings.Split(k, "/")))
	}
	sort.Strings(l.reversed)
	for _, d := range dependencies {
		if d = strings.ToLower(strings.TrimSpace(d)); d != "" {
			l.deps[d] = struct{}{}
		}
	}
	// A secondary marker in a conventional folder is a root only when no
	// project encloses it: a repository whose one marker is src/tsconfig.json
	// still has a project there.
	for _, key := range deferred {
		if l.ProjectOf(key+"/x") == "" {
			l.projectRoots[key] = struct{}{}
		}
	}
	return l
}

// dirSegments splits a directory path into lowercased segments on '/' only.
// pathSegments also splits on '.', which is right for comparing an import path
// with a file path and wrong for naming a directory: `v1.2/x` is two
// directories, not three.
func dirSegments(dir string) []string {
	if dir == "." || dir == "/" || dir == "" {
		return nil
	}
	parts := strings.Split(strings.ToLower(dir), "/")
	out := parts[:0]
	for _, p := range parts {
		if p != "" && p != "." {
			out = append(out, p)
		}
	}
	return out
}

func reverseKey(segs []string) string {
	var b strings.Builder
	for i := len(segs) - 1; i >= 0; i-- {
		b.WriteString(segs[i])
		b.WriteByte('/')
	}
	return b.String()
}

// Known reports whether there is a layout to ask. Every other method answers
// false on a nil Layout, and a caller that needs to tell "no" from "unknown"
// asks this first.
func (l *Layout) Known() bool { return l != nil }

// HasDir reports whether a directory, given as lowercased segments from the
// repository root, holds indexed files.
func (l *Layout) HasDir(segs []string) bool {
	if l == nil {
		return false
	}
	_, ok := l.dirs[strings.Join(segs, "/")]
	return ok
}

// HasDirEnding reports whether some indexed directory's path ends with the
// given segments.
func (l *Layout) HasDirEnding(segs []string) bool {
	if l == nil || len(segs) == 0 {
		return false
	}
	want := reverseKey(segs)
	i := sort.SearchStrings(l.reversed, want)
	return i < len(l.reversed) && strings.HasPrefix(l.reversed[i], want)
}

// HasTopLevelDir reports whether some indexed directory ends with the given
// segments AND does not sit inside a package directory — which is what an
// absolute import of that dotted path could name.
func (l *Layout) HasTopLevelDir(segs []string) bool {
	if l == nil || len(segs) == 0 {
		return false
	}
	want := reverseKey(segs)
	for i := sort.SearchStrings(l.reversed, want); i < len(l.reversed) && strings.HasPrefix(l.reversed[i], want); i++ {
		// The rest of the reversed key is the directory above, innermost first.
		above := strings.Split(strings.TrimSuffix(l.reversed[i][len(want):], "/"), "/")
		for a, b := 0, len(above)-1; a < b; a, b = a+1, b-1 {
			above[a], above[b] = above[b], above[a]
		}
		if len(above) == 1 && above[0] == "" {
			above = nil
		}
		if _, isPackage := l.initDirs[strings.Join(above, "/")]; !isPackage {
			return true
		}
	}
	return false
}

// HasDirNamed reports whether any indexed directory has this name.
func (l *Layout) HasDirNamed(name string) bool {
	if l == nil {
		return false
	}
	_, ok := l.dirNames[strings.ToLower(name)]
	return ok
}

// HasProjectDirNamed reports whether a directory of this name holds a
// project manifest: a crate or package of the repository's own workspace.
func (l *Layout) HasProjectDirNamed(name string) bool {
	if l == nil {
		return false
	}
	name = strings.ToLower(name)
	for k := range l.projectRoots {
		if k == name || strings.HasSuffix(k, "/"+name) {
			return true
		}
	}
	return false
}

// HasRustFile reports whether this exact path is an indexed Rust file.
func (l *Layout) HasRustFile(p string) bool {
	if l == nil {
		return false
	}
	_, ok := l.rustFiles[p]
	return ok
}

// HasStem reports whether any indexed file that can be a module has this name,
// extension aside.
func (l *Layout) HasStem(stem string) bool {
	if l == nil {
		return false
	}
	_, ok := l.stems[strings.ToLower(stem)]
	return ok
}

// IsPackageDir reports whether a directory, as lowercased segments from the
// root, carries a package marker file.
func (l *Layout) IsPackageDir(segs []string) bool {
	if l == nil {
		return false
	}
	_, ok := l.initDirs[strings.Join(segs, "/")]
	return ok
}

// IsModuleRoot reports whether a directory, as lowercased segments from the
// repository root, is the root of a Go module: it holds a go.mod, or it is the
// repository root of a tree that holds none (an index of part of a module).
func (l *Layout) IsModuleRoot(segs []string) bool {
	if l == nil {
		return false
	}
	if _, ok := l.moduleRoots[strings.Join(segs, "/")]; ok {
		return true
	}
	return len(segs) == 0 && len(l.moduleRoots) == 0
}

// HasDirUnderModule reports whether some Go module root has a directory at
// the given path beneath it. With no go.mod in the index the repository root
// stands for the one module.
func (l *Layout) HasDirUnderModule(tail []string) bool {
	if l == nil || len(tail) == 0 {
		return false
	}
	rel := strings.Join(tail, "/")
	if len(l.moduleRoots) == 0 {
		_, ok := l.dirs[rel]
		return ok
	}
	for root := range l.moduleRoots {
		key := rel
		if root != "" {
			key = root + "/" + rel
		}
		if _, ok := l.dirs[key]; ok {
			return true
		}
	}
	return false
}

// SetDependencyManifests records which manifests declare each dependency, by
// the manifest's path. Read before resolution starts and not changed after.
func (l *Layout) SetDependencyManifests(m map[string][]string) {
	if l == nil {
		return
	}
	l.depDirs = make(map[string][]string, len(m))
	for name, files := range m {
		k := strings.ToLower(strings.TrimSpace(name))
		for _, f := range files {
			l.depDirs[k] = append(l.depDirs[k], strings.Join(dirSegments(path.Dir(f)), "/"))
		}
	}
}

// goModuleRootOf is the innermost directory holding a go.mod that encloses
// the file, and false when none does.
func (l *Layout) goModuleRootOf(file string) (string, bool) {
	segs := dirSegments(path.Dir(file))
	for n := len(segs); n >= 0; n-- {
		k := strings.Join(segs[:n], "/")
		if _, ok := l.moduleRoots[k]; ok {
			return k, true
		}
	}
	return "", false
}

// GoDeclaresDependency is DeclaresDependency for a Go import written in the
// file `from`. A go.mod's requirements belong to its own module: a path that
// only OTHER modules of the repository require is not, by that, outside the
// importing file's module. Where the manifests are not known, or the file is
// in no module, it is DeclaresDependency.
func (l *Layout) GoDeclaresDependency(importPath, from string) bool {
	if !l.DeclaresDependency(importPath) {
		return false
	}
	if len(l.depDirs) == 0 || from == "" {
		return true
	}
	own, ok := l.goModuleRootOf(from)
	if !ok {
		return true
	}
	p := strings.ToLower(importPath)
	for {
		if dirs, found := l.depDirs[p]; found {
			for _, d := range dirs {
				if d == own {
					return true
				}
			}
		}
		i := strings.LastIndexByte(p, '/')
		if i <= 0 {
			return false
		}
		p = p[:i]
	}
}

// DeclaresDependency reports whether an import path is, or lies beneath, a
// dependency a manifest declares: `github.com/stretchr/testify/require` under
// a declared `github.com/stretchr/testify`.
func (l *Layout) DeclaresDependency(importPath string) bool {
	if l == nil || len(l.deps) == 0 {
		return false
	}
	p := strings.ToLower(importPath)
	for {
		if _, ok := l.deps[p]; ok {
			return true
		}
		i := strings.LastIndexByte(p, '/')
		if i <= 0 {
			return false
		}
		p = p[:i]
	}
}

// ProjectOf returns the innermost subproject root enclosing p, or "" if p is
// not under any recognized subproject directory.
func (l *Layout) ProjectOf(p string) string {
	if l == nil || len(l.projectRoots) == 0 {
		return ""
	}
	clean := filepath.ToSlash(p)
	dir := path.Dir(clean)
	segs := dirSegments(dir)
	for n := len(segs); n > 0; n-- {
		k := strings.Join(segs[:n], "/")
		if _, ok := l.projectRoots[k]; ok {
			return k
		}
	}
	return ""
}

// PSR4Mapping is one Composer `autoload.psr-4` entry: a PHP namespace prefix
// and the repository directories its classes live in.
type PSR4Mapping struct {
	// Project is the directory of the composer.json, repository-relative
	// ("" is the whole repository).
	Project string
	// Namespace is the prefix without its trailing backslash; "" maps all.
	Namespace string
	Dirs      []string
}

// SetPSR4 records the repository's Composer namespace maps. It is read before
// resolution starts and not changed after.
func (l *Layout) SetPSR4(m []PSR4Mapping) {
	if l == nil {
		return
	}
	l.psr4 = m
}

// PSR4Targets returns the files, lowercased and without the extension, that
// the dotted PHP class name (`App.Util.Helper` for `App\Util\Helper`) names
// through a namespace map of the project the importing file is in, or nil when
// none maps it. Every matching prefix contributes, as Composer tries each.
func (l *Layout) PSR4Targets(fromPath, class string) []string {
	if l == nil || len(l.psr4) == 0 {
		return nil
	}
	var out []string
	for _, m := range l.psr4 {
		if m.Project != "" && !strings.HasPrefix(fromPath, m.Project+"/") {
			continue
		}
		rest := class
		if m.Namespace != "" {
			prefix := strings.ReplaceAll(m.Namespace, `\`, ".") + "."
			if !strings.HasPrefix(class, prefix) {
				continue
			}
			rest = class[len(prefix):]
		}
		if rest == "" {
			continue
		}
		rel := strings.ReplaceAll(rest, ".", "/")
		for _, d := range m.Dirs {
			p := rel
			if d != "" {
				p = d + "/" + rel
			}
			out = append(out, strings.ToLower(p))
		}
	}
	return out
}
