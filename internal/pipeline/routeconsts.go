package pipeline

import (
	"context"
	"path"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze"
	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// routeConsts gives route files the path constants other files declare.
//
// A constant is taken only from the declaration its language's own rules lead
// to: the package a Go or Java import names, the module a JS, Python or Rust
// one resolves to. One declared twice with different values, or reached in a
// way that is not read, stays unread. As with the mount passes, everything is
// worked out again on every run from the route as its file declares it, so a
// constant that changes or goes takes its value with it.
type routeConsts struct {
	ctx   context.Context
	reg   *registry.Registry
	runID int64

	paths   []string            // every file of the run, sorted; read when first needed
	byDir   map[string][]string // the same, by directory
	byBase  map[string][]string // and by base name
	modules map[string]string   // Go module path -> directory
	files   map[string]*api.FileConsts
	js      map[string]*api.JSRouters
	filled  map[string]string
	routes  map[string][]api.Route
	swift   map[string]string // Swift's names have no import to follow
	err     error
}

func newRouteConsts(ctx context.Context, reg *registry.Registry, runID int64) *routeConsts {
	return &routeConsts{ctx: ctx, reg: reg, runID: runID, files: map[string]*api.FileConsts{},
		js: map[string]*api.JSRouters{}, filled: map[string]string{}, routes: map[string][]api.Route{}}
}

func (c *routeConsts) load() bool {
	if c.byDir != nil {
		return c.err == nil
	}
	c.byDir, c.byBase, c.modules = map[string][]string{}, map[string][]string{}, map[string]string{}
	paths, err := c.reg.FilePaths(c.ctx, c.runID)
	if err != nil {
		c.err = err
		return false
	}
	for _, p := range paths {
		c.paths = append(c.paths, p)
	}
	sort.Strings(c.paths)
	for _, p := range c.paths {
		c.byDir[path.Dir(p)] = append(c.byDir[path.Dir(p)], p)
		c.byBase[path.Base(p)] = append(c.byBase[path.Base(p)], p)
	}
	return true
}

func (c *routeConsts) file(p string) *api.FileConsts {
	if f, ok := c.files[p]; ok {
		return f
	}
	content, err := c.reg.FileContent(c.ctx, c.runID, p)
	if err != nil {
		content = ""
	}
	f := api.ReadFileConsts(p, content)
	c.files[p] = f
	return f
}

// fill is a file's text with the names it takes from other files replaced by
// their values.
func (c *routeConsts) fill(file, content string) string {
	if got, ok := c.filled[file]; ok {
		return got
	}
	out := content
	if c.load() {
		value := c.valuesFor(file, content)
		out = api.FillConsts(file, content, func(name string) (string, bool) { return value(name) })
	}
	c.filled[file] = out
	return out
}

func (c *routeConsts) valuesFor(file, content string) func(string) (string, bool) {
	switch ext := path.Ext(file); {
	case ext == ".swift":
		return c.swiftValue
	case registry.IsJSPath(file):
		return func(name string) (string, bool) { return c.jsValue(file, content, name) }
	default:
		c.files[file] = api.ReadFileConsts(file, content)
		return func(name string) (string, bool) { return c.named(file, strings.ReplaceAll(name, "::", "."), 0) }
	}
}

// maxConstHops is how many files a constant defined by another is followed
// through.
const maxConstHops = 6

// named finds the constant a name written in a file stands for, and its value.
func (c *routeConsts) named(file, name string, hops int) (string, bool) {
	if hops > maxConstHops {
		return "", false
	}
	var cands []string
	var key string
	switch path.Ext(file) {
	case ".go":
		cands, key = c.goDecl(file, name)
	case ".java", ".kt", ".kts":
		cands, key = c.jvmDecl(file, name)
	case ".rs":
		cands, key = c.rustDecl(file, name)
	case ".py":
		cands, key = c.pyDecl(file, name)
	case ".php":
		class, _, _ := strings.Cut(name, ".")
		cands, key = c.byBase[class+".php"], name
	}
	val, found := "", false
	for _, p := range cands {
		if capability.IsTestPath(p) {
			continue
		}
		f := c.file(p)
		if !f.Declares(key) {
			continue
		}
		v, ok := f.Value(key, func(n string) (string, bool) { return c.named(p, n, hops+1) })
		if !ok || found && v != val {
			return "", false
		}
		val, found = v, true
	}
	return val, found
}

// goDecl is the files of the package a Go name belongs to.
func (c *routeConsts) goDecl(file, name string) ([]string, string) {
	dir := path.Dir(file)
	if qual, rest, dotted := strings.Cut(name, "."); dotted {
		imp, ok := c.file(file).Imports[qual]
		if !ok || strings.Contains(rest, ".") {
			return nil, ""
		}
		if len(c.modules) == 0 {
			for _, p := range c.byBase["go.mod"] {
				if content, err := c.reg.FileContent(c.ctx, c.runID, p); err == nil {
					if mod := api.GoModulePath(content); mod != "" {
						c.modules[mod] = path.Dir(p)
					}
				}
			}
		}
		if dir, ok = api.GoPackageDir(imp, c.modules); !ok {
			return nil, ""
		}
		name = rest
	}
	return withExt(c.byDir[path.Clean(dir)], ".go"), name
}

// jvmDecl is the files that may declare a Java or Kotlin constant: those of
// the package an import, or the file's own package, names.
func (c *routeConsts) jvmDecl(file, name string) ([]string, string) {
	from := c.file(file)
	segs := strings.Split(name, ".")
	var full []string // the dotted names the name may be short for
	if imp, ok := from.Imports[segs[0]]; ok {
		full = []string{strings.Join(append([]string{imp}, segs[1:]...), ".")}
	} else {
		full = append(full, strings.TrimPrefix(from.Package+"."+name, "."))
		for _, w := range from.Wildcards {
			full = append(full, w+"."+name)
		}
	}
	for _, dotted := range full {
		parts := strings.Split(dotted, ".")
		// Type.NAME in the package before it, or a Kotlin file's own NAME.
		for _, k := range []int{2, 1} {
			if len(parts) < k {
				continue
			}
			pkg, key := strings.Join(parts[:len(parts)-k], "."), strings.Join(parts[len(parts)-k:], ".")
			var cands []string
			if k == 2 {
				cands = append(append(cands, c.byBase[parts[len(parts)-2]+".java"]...), c.byBase[parts[len(parts)-2]+".kt"]...)
			}
			cands = append(cands, c.kotlinPackage(file, pkg)...)
			var hit []string
			for _, p := range cands {
				if f := c.file(p); f.Package == pkg && f.Declares(key) && p != file {
					hit = append(hit, p)
				}
			}
			if len(hit) > 0 {
				return hit, key
			}
		}
	}
	return nil, ""
}

// kotlinPackage is the Kotlin files of a package: by convention those of the
// directory its last names spell, or of the asking file's own directory.
func (c *routeConsts) kotlinPackage(file, pkg string) []string {
	out := withExt(c.byDir[path.Dir(file)], ".kt")
	last := pkg[strings.LastIndex(pkg, ".")+1:]
	for dir, files := range c.byDir {
		if dir != path.Dir(file) && path.Base(dir) == last {
			out = append(out, withExt(files, ".kt")...)
		}
	}
	sort.Strings(out)
	return out
}

func (c *routeConsts) rustDecl(file, name string) ([]string, string) {
	segs := strings.Split(name, ".")
	if full, ok := c.file(file).Imports[segs[0]]; ok {
		segs = append(strings.Split(full, "/"), segs[1:]...)
	} else if len(segs) == 1 {
		return nil, ""
	}
	for len(segs) > 1 && (segs[0] == "crate" || segs[0] == "self" || segs[0] == "super") {
		segs = segs[1:]
	}
	key := segs[len(segs)-1]
	if len(segs) == 1 { // crate::NAME: the crate's root file
		var out []string
		for _, base := range []string{"main.rs", "lib.rs"} {
			for _, p := range c.byBase[base] {
				if path.Dir(p) == "." || strings.HasPrefix(file, path.Dir(p)+"/") {
					out = append(out, p)
				}
			}
		}
		return out, key
	}
	module := strings.Join(segs[:len(segs)-1], "/")
	var out []string
	for _, p := range append(append([]string{}, c.byBase[segs[len(segs)-2]+".rs"]...), c.byBase["mod.rs"]...) {
		if rustModuleIs(p, module) {
			out = append(out, p)
		}
	}
	if len(out) > 1 {
		return nil, "" // two crates of a workspace with a module of the name
	}
	return out, key
}

func (c *routeConsts) pyDecl(file, name string) ([]string, string) {
	content, err := c.reg.FileContent(c.ctx, c.runID, file)
	if err != nil {
		return nil, ""
	}
	pyFiles := withExt(c.paths, ".py")
	info := api.PyRouters{Imports: api.PythonImports([]byte(content))}
	if mod, variable, ok := info.ResolveMountTarget(name); ok {
		if target, _ := resolvePyModule(file, mod, pyFiles); target != "" {
			return []string{target}, variable
		}
	}
	// Paths.USERS, with the class imported from its module.
	if head, attr, dotted := strings.Cut(name, "."); dotted && !strings.Contains(attr, ".") {
		if imp := info.Imports[head]; imp.Name != "" {
			if target, _ := resolvePyModule(file, imp.Module, pyFiles); target != "" {
				return []string{target}, imp.Name + "." + attr
			}
		}
	}
	return nil, ""
}

func (c *routeConsts) routersJS(file, content string) *api.JSRouters {
	if r, ok := c.js[file]; ok {
		return r
	}
	r := api.ExpressRouters([]byte(content))
	c.js[file] = &r
	return &r
}

func (c *routeConsts) jsValue(file, content, name string) (string, bool) {
	head, member, _ := strings.Cut(name, ".")
	imp, ok := c.routersJS(file, content).Imports[head]
	if !ok {
		return "", false
	}
	from := api.ResolveJSModulePath(file, imp.Module, c.paths)
	if from == "" {
		return "", false
	}
	text, err := c.reg.FileContent(c.ctx, c.runID, from)
	if err != nil {
		return "", false
	}
	return c.routersJS(from, text).ExportedConst(imp, member)
}

// swiftValue is a `Type.name` constant: a module's files see one another
// without an import, so it is the one value the run's files give the name.
func (c *routeConsts) swiftValue(name string) (string, bool) {
	if c.swift == nil {
		c.swift = map[string]string{}
		bad := map[string]bool{}
		for _, p := range withExt(c.paths, ".swift") {
			if capability.IsTestPath(p) {
				continue
			}
			for n, v := range c.file(p).Values() {
				if old, seen := c.swift[n]; seen && old != v {
					bad[n] = true
				}
				c.swift[n] = v
			}
		}
		for n := range bad {
			delete(c.swift, n)
		}
	}
	v, ok := c.swift[name]
	return v, ok
}

func withExt(paths []string, ext string) []string {
	var out []string
	for _, p := range paths {
		if strings.HasSuffix(p, ext) {
			out = append(out, p)
		}
	}
	return out
}

// rawRoute is a route as its own file declares it, with the constants of
// other files read.
type rawRoute struct {
	sig string
	// reread is set when the route's file was read again for a part its
	// identity leaves unread; doc and conf are then what that reading says.
	reread bool
	doc    string
	conf   model.Confidence
}

// route is an endpoint's route before any mount. ok is false for an endpoint
// that is not named after one.
func (c *routeConsts) route(e registry.EndpointRow) (rawRoute, bool) {
	sig, ok := analyze.EndpointSignature(e.FQN, e.Path)
	if !ok || !unreadPath(sig) || analyze.IsDerivedEndpointFQN(e.FQN) {
		return rawRoute{sig: sig}, ok
	}
	content, err := c.reg.FileContent(c.ctx, c.runID, e.Path)
	if err != nil {
		return rawRoute{sig: sig}, true
	}
	text := c.fill(e.Path, content)
	if text == content && e.Doc != "" {
		return rawRoute{sig: sig}, true // the note of its own file still stands
	}
	before, seen := c.routes[e.Path]
	after := c.routes[e.Path+"\x00"]
	if !seen {
		before, after = api.Extract(e.Path, []byte(content)), api.Extract(e.Path, []byte(text))
		c.routes[e.Path], c.routes[e.Path+"\x00"] = before, after
	}
	// The same call read twice: the n-th route of its line and handler.
	n, at := 0, -1
	for _, r := range before {
		if r.Line != e.Line {
			continue
		}
		if r.Signature() == sig {
			at = n
			break
		}
		n++
	}
	count := 0
	for _, r := range before {
		if r.Line == e.Line {
			count++
		}
	}
	var line []api.Route
	for _, r := range after {
		if r.Line == e.Line {
			line = append(line, r)
		}
	}
	if at < 0 || len(line) != count || line[at].Method != before[indexOnLine(before, e.Line, at)].Method {
		return rawRoute{sig: sig}, true
	}
	r := line[at]
	return rawRoute{sig: r.Signature(), reread: true, doc: r.Unresolved, conf: r.Confidence}, true
}

func indexOnLine(routes []api.Route, line, n int) int {
	for i, r := range routes {
		if r.Line == line {
			if n == 0 {
				return i
			}
			n--
		}
	}
	return 0
}

// unreadPath reports whether a signature shows a part that was not read: the
// mark itself, or a substitution kept as it is written.
func unreadPath(sig string) bool {
	if strings.Contains(sig, api.UnreadPart) || strings.Contains(sig, "${") {
		return true
	}
	_, p, _ := strings.Cut(sig, " ")
	i := strings.IndexByte(p, '{')
	if i < 0 {
		return false
	}
	// A Python f-string's {paths.USERS} beside a parameter's {id}.
	name, _, _ := strings.Cut(p[i+1:], "}")
	return !strings.HasPrefix(p, "/") || strings.Contains(name, ".") || name != "" && name == strings.ToUpper(name)
}

// ReadJavaRouteConstants names each Java route whose path uses a constant of
// another file. No Java framework read here mounts one file's routes from
// another, so there is no mount pass to do it.
func ReadJavaRouteConstants(ctx context.Context, reg *registry.Registry, runID int64) (RouteMountStats, error) {
	return readRouteConstants(ctx, reg, runID, ".java")
}

func readRouteConstants(ctx context.Context, reg *registry.Registry, runID int64, ext string) (RouteMountStats, error) {
	var st RouteMountStats
	endpoints, err := reg.EndpointsIn(ctx, runID, ext)
	if err != nil || len(endpoints) == 0 {
		return st, err
	}
	consts := newRouteConsts(ctx, reg, runID)
	notes := newMountNotes(ctx, reg, runID)
	renames := map[int64]string{}
	for _, e := range endpoints {
		raw, ok := consts.route(e)
		if !ok {
			continue
		}
		notes.set(e, raw, "")
		if raw.sig != e.Name {
			renames[e.ID] = raw.sig
		}
	}
	st.Renamed = len(renames)
	if err := notes.write(); err != nil {
		return st, err
	}
	return st, reg.RenameEndpoints(ctx, renames)
}
