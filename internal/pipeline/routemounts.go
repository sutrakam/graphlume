package pipeline

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/sutrakam/graphlume/internal/analyze"
	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// RouteMountStats is what the Python router-mount pass did.
type RouteMountStats struct {
	// Mounts is how many routers in one file are mounted from another.
	Mounts int
	// Renamed is how many endpoints changed name in this pass.
	Renamed int
	// Ambiguous counts routers mounted under more than one distinct prefix,
	// or whose module the imports name more than one file for. Their routes
	// keep the path their own file gives them rather than one of several.
	Ambiguous int
	// Derived is how many endpoints were added for routes served more than
	// once: a router factory's routes at each call site past the first, a
	// table loop's routes for each row of an imported table past the first.
	Derived int
	// ViewSets is how many DRF viewsets registered in one file and declared
	// in another had their routes derived; UnresolvedViewSets how many were
	// left without routes because their class, or a base of it, could not
	// be read. ViewsBound is how many class-based views' routes were bound
	// to the methods they run.
	ViewSets, UnresolvedViewSets, ViewsBound int
}

func anyDjangoURLConf(paths map[int64]string) bool {
	for _, p := range paths {
		if api.IsDjangoURLConf(p) {
			return true
		}
	}
	return false
}

// mountNode is a router variable in a file.
type mountNode struct{ file, variable string }

type mountEdge struct {
	parent mountNode
	// prefix is what the mount adds below the parent's own prefix chain: the
	// parent's in-file prefix, then the call's prefix=.
	prefix string
}

// MountPythonRouters gives each Python route the prefix of the router mount
// that serves it from another file.
//
// Extract reads one file at a time, so a route in users.py mounted by
// main.py's `app.include_router(users.router, prefix="/users")` was indexed as
// "GET /{id}". This pass sees the whole run, joins mounts to the routers they
// name through each mounting file's imports, and renames the endpoint
// "GET /users/{id}" so reports, client binding and runtime traces see the URL
// the service actually answers.
//
// The name is recomputed from the route's own path, kept in its FQN, every
// time: a mount removed or a prefix changed in an incremental run moves the
// name back, and running the pass twice changes nothing. Only the display
// name changes; the FQN, which is the symbol's identity, does not.
//
// A router mounted under two different prefixes is served at both. One symbol
// cannot hold two paths, so it is left as its file declares it and counted.
func MountPythonRouters(ctx context.Context, reg *registry.Registry, runID int64) (RouteMountStats, error) {
	var st RouteMountStats
	endpoints, err := reg.PythonEndpoints(ctx, runID)
	if err != nil {
		return st, err
	}
	paths, err := reg.FilePaths(ctx, runID)
	if err != nil {
		return st, err
	}
	if len(endpoints) == 0 && !anyDjangoURLConf(paths) {
		return st, nil
	}
	mountFiles, err := reg.PythonMountFiles(ctx, runID)
	if err != nil {
		return st, err
	}
	pyFiles := make([]string, 0, len(paths))
	for _, p := range paths {
		if strings.HasSuffix(p, ".py") {
			pyFiles = append(pyFiles, p)
		}
	}
	sort.Strings(pyFiles)

	mounted := map[mountNode]string{}
	bad := map[mountNode]bool{}
	var reached pyReached
	consts := newRouteConsts(ctx, reg, runID)
	if len(mountFiles) > 0 {
		for i, f := range mountFiles {
			if api.PythonRouters([]byte(f.Content)).Unread() {
				mountFiles[i].Content = consts.fill(f.Path, f.Content)
			}
		}
		mounted, bad, reached, st = pythonMountChains(mountFiles, pyFiles)
	}

	src := newPySources(ctx, reg, runID)
	for _, f := range mountFiles {
		src.put(f.Path, f.Content)
	}

	// Which router each file's routes are declared on, read only for files
	// that have a mounted router.
	receivers := map[string]map[int]string{}
	for _, nodes := range []map[mountNode]bool{bad, nodesOf(mounted)} {
		for n := range nodes {
			if _, done := receivers[n.file]; !done {
				receivers[n.file] = src.routers(n.file).Receivers
			}
		}
	}
	// ownPrefix is the prefix a router's declaration gives it.
	ownPrefix := func(file, router string) string { return src.routers(file).Own[router] }
	mountedName := func(file string, line int, raw string) string {
		if recv, ok := receivers[file][line]; ok {
			if prefix, ok := mounted[mountNode{file, recv}]; ok {
				if method, p, ok := strings.Cut(raw, " "); ok {
					if own := ownPrefix(file, recv); own != "" && reached.replaced[mountNode{file, recv}] {
						// url_prefix= of register_blueprint stands in for it.
						p = strings.TrimPrefix(p, own)
					}
					return method + " " + api.JoinRoutePath(prefix, p)
				}
			}
		}
		return raw
	}

	// Routes served once per factory call or per table row.
	exp, expSt, err := pythonRouteExpansions(ctx, reg, runID, endpoints, pyFiles, src, mounted, bad)
	if err != nil {
		return st, err
	}
	st.Ambiguous += expSt.Ambiguous

	renames := map[int64]string{}
	notes := newMountNotes(ctx, reg, runID)
	docs, confs := notes.docs, notes.confs
	var derived []registry.DerivedEndpoint
	for _, e := range endpoints {
		if analyze.IsDerivedEndpointFQN(e.FQN) {
			continue
		}
		route, ok := consts.route(e)
		if !ok {
			continue
		}
		raw := route.sig
		want := mountedName(e.Path, e.Line, raw)
		resolvedDoc := e.Doc
		if list := exp[e.ID]; len(list) > 0 {
			want = list[0].sig
			if list[0].confidence != e.Confidence {
				confs[e.ID] = list[0].confidence
			}
			for _, x := range list[1:] {
				doc := mountNote("", x.sig, false)
				if x.runtime {
					doc = api.RuntimeRouteDoc
				}
				if doc != "" && x.confidence == model.ConfidenceHigh {
					x.confidence = model.ConfidenceMedium
				}
				derived = append(derived, registry.DerivedEndpoint{
					Path: x.file, Line: x.line, Name: x.sig,
					FQN:        analyze.DerivedEndpointFQN(x.file, x.sig, fmt.Sprintf("%s:%d", e.Path, e.Line)),
					Handler:    e.Handler,
					Doc:        doc,
					Confidence: x.confidence,
					Template:   e.ID,
				})
			}
			if e.Doc == api.RuntimeRouteDoc || e.Doc == api.RuntimeRouteResolvedDoc {
				resolvedDoc = api.RuntimeRouteResolvedDoc
				if list[0].runtime {
					resolvedDoc = api.RuntimeRouteDoc
				}
			}
		} else if e.Doc == api.RuntimeRouteResolvedDoc {
			resolvedDoc = api.RuntimeRouteDoc // its table or call is gone
		}
		if resolvedDoc != e.Doc {
			docs[e.ID] = resolvedDoc
		}
		note := mountNote(raw, want, len(exp[e.ID]) == 0 && bad[mountNode{e.Path, receivers[e.Path][e.Line]}])
		if note == "" && len(exp[e.ID]) == 0 && !capability.IsTestPath(e.Path) {
			info := src.routers(e.Path)
			node := mountNode{e.Path, info.Receivers[e.Line]}
			if _, router := info.Own[node.variable]; router && !reached.nodes[node] {
				note = api.UnfoundMountDoc
			}
		}
		notes.set(e, route, note)
		if want != e.Name {
			renames[e.ID] = want
		}
	}
	st.Renamed = len(renames)
	if err := reg.RenameEndpoints(ctx, renames); err != nil {
		return st, err
	}
	// DRF viewsets and Django view classes declared in another file than
	// their urlconf.
	var vst pyViewStats
	derived = append(derived, pythonViewSetEndpoints(pyFiles, src, mounted, bad, &vst)...)
	if err := bindPythonViewClasses(ctx, reg, runID, endpoints, pyFiles, src, &vst); err != nil {
		return st, err
	}
	st.ViewSets, st.UnresolvedViewSets, st.ViewsBound = vst.ViewSets, vst.Unresolved, vst.ViewsBound
	if err := notes.write(); err != nil {
		return st, err
	}
	n, err := reg.ReplaceDerivedEndpoints(ctx, runID, analyze.DerivedEndpointMarker, derived)
	st.Derived = n
	return st, err
}

// pythonMountPrefixes resolves every cross-file mount and returns, for each
// mounted router, the prefix its routes gain.
func pythonMountPrefixes(mountFiles []registry.FileText, pyFiles []string) (map[mountNode]string, RouteMountStats) {
	out, _, _, st := pythonMountChains(mountFiles, pyFiles)
	return out, st
}

// pyReached is what the mounts of a run say beside the prefixes: the routers
// something mounts, and those whose own prefix a mount replaces.
type pyReached struct {
	nodes, replaced map[mountNode]bool
}

// pythonMountChains is pythonMountPrefixes with the routers whose prefix is
// ambiguous (mounted under two, or through a cycle) named as well.
func pythonMountChains(mountFiles []registry.FileText, pyFiles []string) (map[mountNode]string, map[mountNode]bool, pyReached, RouteMountStats) {
	var st RouteMountStats
	incoming := map[mountNode][]mountEdge{}
	reached := pyReached{map[mountNode]bool{}, map[mountNode]bool{}}
	for _, f := range mountFiles {
		// A test builds its own app and mounts the router under it, often at
		// another prefix. That is not how the service serves it, and counting
		// it would make every tested router look mounted twice.
		if capability.IsTestPath(f.Path) {
			continue
		}
		info := api.PythonRouters([]byte(f.Content))
		for _, m := range info.Mounts {
			mod, variable, ok := m.Module, api.DjangoURLPatterns, m.Module != ""
			if !ok {
				mod, variable, ok = info.ResolveMountTarget(m.Child)
			}
			if !ok {
				// A router of the same file: Extract gave it the prefixes of
				// this file, and it has those of its parent's own mounts.
				child, parent := mountNode{f.Path, m.Child}, mountNode{f.Path, m.Parent}
				reached.nodes[child] = true
				if _, router := info.Own[m.Child]; router && child != parent {
					incoming[child] = append(incoming[child], mountEdge{parent: parent})
				}
				continue
			}
			target, tie := resolvePyModule(f.Path, mod, pyFiles)
			if target == "" {
				if tie {
					st.Ambiguous++
				}
				continue // a module outside the repository: nothing to rename
			}
			if target == f.Path {
				continue // a router of the same file: Extract applied it
			}
			child := mountNode{target, variable}
			reached.nodes[child] = true
			reached.replaced[child] = reached.replaced[child] || m.Replaces
			incoming[child] = append(incoming[child], mountEdge{
				parent: mountNode{f.Path, m.Parent},
				prefix: joinPrefix(info.Prefixes[m.Parent], m.Prefix),
			})
		}
	}

	mounted, bad, st := resolveMountChainsFull(incoming, st)
	return mounted, bad, reached, st
}

func nodesOf(mounted map[mountNode]string) map[mountNode]bool {
	out := make(map[mountNode]bool, len(mounted))
	for n := range mounted {
		out[n] = true
	}
	return out
}

// anyRouter stands for every router of a file, when a mount names a module
// whose exported router the file does not say.
const anyRouter = "*"

// resolveMountChainsFull composes each mounted router's prefix from the chain
// of mounts above it. A router reached under two different full prefixes, or
// through a cycle, is counted as ambiguous, left out, and returned in the
// second map.
func resolveMountChainsFull(incoming map[mountNode][]mountEdge, st RouteMountStats) (map[mountNode]string, map[mountNode]bool, RouteMountStats) {
	edgesOf := func(n mountNode) []mountEdge {
		edges := incoming[n]
		if n.variable != anyRouter {
			edges = append(edges[:len(edges):len(edges)], incoming[mountNode{n.file, anyRouter}]...)
		}
		return edges
	}
	memo := map[mountNode]string{}
	bad := map[mountNode]bool{}
	visiting := map[mountNode]bool{}
	var chain func(n mountNode) (string, bool)
	chain = func(n mountNode) (string, bool) {
		if p, ok := memo[n]; ok {
			return p, true
		}
		if bad[n] || visiting[n] {
			return "", false // ambiguous, or a cycle
		}
		edges := edgesOf(n)
		if len(edges) == 0 {
			return "", true
		}
		visiting[n] = true
		defer delete(visiting, n)
		got := ""
		for i, e := range edges {
			above, ok := chain(e.parent)
			if !ok {
				bad[n] = true
				return "", false
			}
			full := joinPrefix(above, e.prefix)
			if i > 0 && full != got {
				bad[n] = true
				return "", false
			}
			got = full
		}
		memo[n] = got
		return got, true
	}

	out := map[mountNode]string{}
	children := make([]mountNode, 0, len(incoming))
	for n := range incoming {
		children = append(children, n)
	}
	sort.Slice(children, func(i, j int) bool {
		if children[i].file != children[j].file {
			return children[i].file < children[j].file
		}
		return children[i].variable < children[j].variable
	})
	for _, n := range children {
		st.Mounts++
		p, ok := chain(n)
		if !ok {
			st.Ambiguous++
			continue
		}
		if p != "" {
			out[n] = p
		}
	}
	return out, bad, st
}

func joinPrefix(a, b string) string {
	switch {
	case a == "":
		return api.JoinRoutePath("", b)
	case b == "":
		return api.JoinRoutePath(a, "")
	default:
		return api.JoinRoutePath(a, b)
	}
}

// resolvePyModule finds the file a module path names, from the file that
// imports it. A relative module is resolved against the importer's package;
// an absolute one is matched by path suffix, because the source root
// (src/, backend/, the repository root) is not known, and when several files
// match, the one sharing the most directories with the importer wins. A tie
// is refused, and reported as a tie.
func resolvePyModule(importer, module string, pyFiles []string) (file string, tie bool) {
	dots := len(module) - len(strings.TrimLeft(module, "."))
	rest := strings.ReplaceAll(module[dots:], ".", "/")
	if dots > 0 {
		base := path.Dir(importer)
		for i := 1; i < dots; i++ {
			base = path.Dir(base)
		}
		for _, cand := range []string{path.Join(base, rest) + ".py", path.Join(base, rest, "__init__.py")} {
			cand = strings.TrimPrefix(cand, "./")
			if containsSorted(pyFiles, cand) {
				return cand, false
			}
		}
		return "", false
	}
	if rest == "" {
		return "", false
	}
	var matches []string
	for _, suffix := range []string{rest + ".py", rest + "/__init__.py"} {
		under := "/" + suffix // once, not once per file: this runs for every import of every file
		for _, f := range pyFiles {
			if f == suffix || strings.HasSuffix(f, under) {
				matches = append(matches, f)
			}
		}
	}
	switch len(matches) {
	case 0:
		return "", false
	case 1:
		return matches[0], false
	}
	best, bestScore, tie := "", -1, false
	for _, m := range matches {
		s := sharedDirs(importer, m)
		switch {
		case s > bestScore:
			best, bestScore, tie = m, s, false
		case s == bestScore:
			tie = true
		}
	}
	if tie {
		return "", true
	}
	return best, false
}

// pyModules is a run's Python files by the last name of the module each is, so
// that following an import does not read the whole list.
type pyModules map[string][]string

func newPyModules(sorted []string) pyModules {
	m := pyModules{}
	for _, f := range sorted {
		name := strings.TrimSuffix(path.Base(f), ".py")
		m[name] = append(m[name], f)
		if name == "__init__" {
			if pkg := path.Base(path.Dir(f)); pkg != name {
				m[pkg] = append(m[pkg], f)
			}
		}
	}
	return m
}

// resolve is resolvePyModule over the files that can be the module.
func (m pyModules) resolve(importer, module string) (file string, tie bool) {
	rest := strings.TrimLeft(module, ".")
	name := rest[strings.LastIndex(rest, ".")+1:]
	if name == "" {
		dir := path.Dir(importer)
		for i := 1; i < len(module); i++ {
			dir = path.Dir(dir)
		}
		name = path.Base(dir)
	}
	return resolvePyModule(importer, module, m[name])
}

func containsSorted(sorted []string, s string) bool {
	i := sort.SearchStrings(sorted, s)
	return i < len(sorted) && sorted[i] == s
}

// sharedDirs counts the leading directories two paths have in common.
func sharedDirs(a, b string) int {
	as := strings.Split(path.Dir(a), "/")
	bs := strings.Split(path.Dir(b), "/")
	n := 0
	for n < len(as) && n < len(bs) && as[n] == bs[n] && as[n] != "." {
		n++
	}
	return n
}

// MountExpressRouters gives each Express route the prefix of the router mount
// that serves it from another file: `app.use('/api/users', auth, users)` with
// users required from ./routes/users. It works as MountPythonRouters does:
// mounts compose through routers mounted on mounted routers, a router served
// under two prefixes keeps its own path and is counted, mounts made by tests
// are ignored, and every name is recomputed from the route's own path so a
// removed mount moves the name back.
func MountExpressRouters(ctx context.Context, reg *registry.Registry, runID int64) (RouteMountStats, error) {
	var st RouteMountStats
	endpoints, err := reg.ExpressEndpoints(ctx, runID)
	if err != nil || len(endpoints) == 0 {
		return st, err
	}
	mountFiles, err := reg.ExpressMountFiles(ctx, runID)
	if err != nil {
		return st, err
	}

	parsed := map[string]api.JSRouters{}
	read := func(file string) api.JSRouters {
		if r, ok := parsed[file]; ok {
			return r
		}
		content, err := reg.FileContent(ctx, runID, file)
		r := api.JSRouters{}
		if err == nil {
			r = api.ExpressRouters([]byte(content))
		}
		parsed[file] = r
		return r
	}
	consts := newRouteConsts(ctx, reg, runID)
	for i, mf := range mountFiles {
		if jsNamedPrefix.MatchString(mf.Content) {
			mountFiles[i].Content = consts.fill(mf.Path, mf.Content)
		}
	}
	// Reading each file is independent, and there can be thousands.
	infos := make([]api.JSRouters, len(mountFiles))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(max(1, runtime.GOMAXPROCS(0)/2), len(mountFiles)) {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < len(mountFiles); i = int(next.Add(1)) - 1 {
				infos[i] = api.ExpressRouters([]byte(mountFiles[i].Content))
			}
		})
	}
	wg.Wait()
	for i, mf := range mountFiles {
		parsed[mf.Path] = infos[i]
	}

	mounted, bad := map[mountNode]string{}, map[mountNode]bool{}
	incoming := map[mountNode][]mountEdge{}
	if len(mountFiles) > 0 {
		paths, err := reg.FilePaths(ctx, runID)
		if err != nil {
			return st, err
		}
		jsFiles := make([]string, 0, len(paths))
		for _, p := range paths {
			if registry.IsJSPath(p) {
				jsFiles = append(jsFiles, p)
			}
		}
		sort.Strings(jsFiles)

		for _, mf := range mountFiles {
			if capability.IsTestPath(mf.Path) {
				continue // a test's own app, not where the service serves the router
			}
			info := parsed[mf.Path]
			for _, m := range info.Mounts {
				mod, export, ok := info.ResolveMountTarget(m)
				if !ok {
					continue
				}
				target := api.ResolveJSModulePath(mf.Path, mod, jsFiles)
				if target == "" || target == mf.Path {
					continue
				}
				target, export = passedOn(target, export, jsFiles, read)
				variable := read(target).RouterFor(export)
				if variable == "" || m.Plugin {
					variable = anyRouter
				}
				prefix := info.ResolvePrefix(m, func(imp api.JSImport, member string) (string, bool) {
					from := api.ResolveJSModulePath(mf.Path, imp.Module, jsFiles)
					if from == "" {
						return "", false
					}
					return read(from).ExportedConst(imp, member)
				})
				if m.Plugin && read(target).Wrapped {
					prefix = "" // fastify-plugin breaks the encapsulation a prefix needs
				}
				child := mountNode{target, variable}
				incoming[child] = append(incoming[child], mountEdge{
					parent: mountNode{mf.Path, m.Parent},
					prefix: joinPrefix(info.Prefixes[m.Parent], prefix),
				})
			}
			for _, a := range info.Autoloads {
				for _, target := range autoloaded(mf.Path, a, jsFiles) {
					prefix := a.PrefixOf(strings.TrimPrefix(target, autoloadDir(mf.Path, a)+"/"), read(target).AutoPrefix)
					if read(target).Wrapped {
						prefix = ""
					}
					child := mountNode{target, anyRouter}
					incoming[child] = append(incoming[child], mountEdge{
						parent: mountNode{mf.Path, a.Parent},
						prefix: joinPrefix(info.Prefixes[a.Parent], prefix),
					})
				}
			}
		}
		// A router mounted on another of its own file is served wherever that
		// one is.
		isMounted := func(file string) func(string) bool {
			return func(name string) bool { return len(incoming[mountNode{file, name}]) > 0 }
		}
		for _, edges := range incoming {
			for i, e := range edges {
				if root := read(e.parent.file).MountRoot(e.parent.variable, isMounted(e.parent.file)); root != "" {
					edges[i].parent.variable = root
				}
			}
		}
		mounted, bad, st = resolveMountChainsFull(incoming, st)
	}

	inApp, err := nestModulePrefixes(ctx, reg, runID, endpoints)
	if err != nil {
		return st, err
	}
	nest, nestUnsure, nestAmbiguous, err := nestGlobalPrefixes(ctx, reg, runID, endpoints)
	if err != nil {
		return st, err
	}
	st.Ambiguous += nestAmbiguous
	notes := newMountNotes(ctx, reg, runID)

	renames := map[int64]string{}
	for _, e := range endpoints {
		route, ok := consts.route(e)
		if !ok {
			continue
		}
		raw := route.sig
		want := raw
		prefix, several := expressPrefixFor(mounted, bad, read, e)
		if prefix != "" {
			want = underPrefix(raw, prefix)
		}
		if prefix := inApp.prefix(e); prefix != "" {
			want = underPrefix(want, prefix)
		}
		if prefix, ok := nest[e.Path]; ok {
			want = underPrefix(want, prefix)
		}
		note := mountNote(raw, want, several || nestUnsure[e.Path] || inApp.unsure(e))
		if note == "" && want == raw && neverMounted(read, incoming, e) {
			note = api.UnfoundMountDoc
		}
		notes.set(e, route, note)
		if want != e.Name {
			renames[e.ID] = want
		}
	}
	st.Renamed = len(renames)
	if err := notes.write(); err != nil {
		return st, err
	}
	return st, reg.RenameEndpoints(ctx, renames)
}

// expressPrefixFor is the mount prefix of the router an endpoint's route is
// declared on, falling back to a mount of the whole file. several is true
// when there is more than one and none was chosen.
func expressPrefixFor(mounted map[mountNode]string, bad map[mountNode]bool, read func(string) api.JSRouters, e registry.EndpointRow) (prefix string, several bool) {
	if !mountedFile(mounted, bad, e.Path) {
		return "", false
	}
	if info := read(e.Path); info.Receivers[e.Line] != "" {
		recv := info.MountRoot(info.Receivers[e.Line], func(name string) bool {
			n := mountNode{e.Path, name}
			_, ok := mounted[n]
			return ok || bad[n]
		})
		if recv != "" {
			n := mountNode{e.Path, recv}
			return mounted[n], bad[n]
		}
	}
	n := mountNode{e.Path, anyRouter}
	return mounted[n], bad[n]
}

// passedOn follows an export to the module that declares it, through modules
// that only pass it on (a routes/index.ts).
func passedOn(file, export string, jsFiles []string, read func(string) api.JSRouters) (string, string) {
	for hop := 0; hop < maxConstHops; hop++ {
		from, ok, stars := read(file).PassedOn(export)
		if !ok {
			found := ""
			for _, s := range stars {
				if t := api.ResolveJSModulePath(file, s, jsFiles); t != "" && t != file && read(t).RouterFor(export) != "" {
					if found != "" {
						return file, export
					}
					found = t
				}
			}
			if found == "" {
				return file, export
			}
			file = found
			continue
		}
		next := api.ResolveJSModulePath(file, from.Module, jsFiles)
		if next == "" || next == file {
			return file, export
		}
		file, export = next, from.Name
	}
	return file, export
}

func autoloadDir(from string, a api.JSAutoload) string { return path.Join(path.Dir(from), a.Dir) }

// autoloaded is the plugin files @fastify/autoload takes from a directory: of
// one holding an index file, that file only.
func autoloaded(from string, a api.JSAutoload, jsFiles []string) []string {
	dir := autoloadDir(from, a)
	if dir == "." || strings.HasPrefix(dir, "..") {
		return nil
	}
	index := map[string]bool{}
	var under []string
	for _, f := range jsFiles {
		if strings.HasPrefix(f, dir+"/") && f != from && !capability.IsTestPath(f) {
			under = append(under, f)
			if base := path.Base(f); strings.TrimSuffix(base, path.Ext(base)) == "index" {
				index[path.Dir(f)] = true
			}
		}
	}
	var out []string
	for _, f := range under {
		base := path.Base(f)
		if !index[path.Dir(f)] || strings.TrimSuffix(base, path.Ext(base)) == "index" {
			out = append(out, f)
		}
	}
	return out
}

// neverMounted reports whether a route's router is made for another file to
// mount and no code of the run mounts it: the prefix it is served under, if
// any, is not known.
func neverMounted(read func(string) api.JSRouters, incoming map[mountNode][]mountEdge, e registry.EndpointRow) bool {
	info := read(e.Path)
	root := info.Receivers[e.Line]
	for i := 0; i < 32; i++ {
		up, ok := info.Parents[root]
		if !ok {
			break
		}
		root = up
	}
	if !info.Made[root] {
		return false
	}
	for _, name := range []string{root, anyRouter} {
		if len(incoming[mountNode{e.Path, name}]) > 0 {
			return false
		}
	}
	return true
}

// jsNamedPrefix is a mount whose first argument, or prefix option, is a name.
var jsNamedPrefix = regexp.MustCompile("\\.(?:use|route|basePath|prefix|setGlobalPrefix)\\s*\\(\\s*[A-Za-z_$`][^()]*,|\\.(?:basePath|prefix|setGlobalPrefix)\\s*\\(\\s*[A-Za-z_$`]|\\bprefix\\s*:\\s*[A-Za-z_$`]")

func mountedFile(mounted map[mountNode]string, bad map[mountNode]bool, file string) bool {
	for n := range mounted {
		if n.file == file {
			return true
		}
	}
	for n := range bad {
		if n.file == file {
			return true
		}
	}
	return false
}

// nestSetGlobalPrefix is app.setGlobalPrefix('api') or ('api', { ... }), with
// any expression for the prefix.
var nestSetGlobalPrefix = regexp.MustCompile("\\.setGlobalPrefix\\(\\s*((?:'[^']*'|\"[^\"]*\"|`[^`]*`|\\([^()]*\\)|[^,()'\"`])+?)\\s*([,)])")

// nestGlobalPrefixes finds, for each NestJS controller file that declares
// endpoints, the global prefix its application sets with app.setGlobalPrefix.
//
// The call is in the application's bootstrap (main.ts) and applies to every
// controller of that application: the files under the directory of the
// nearest package.json above it, or above the bootstrap's own src directory
// when there is none. Composed in this pass and not in a second one, because
// this pass recomputes every JS/TS endpoint's name from its route: a pass of
// its own would undo this one's work and redo its own on every resolve.
//
// A call with options (`{ exclude: [...] }`) serves some routes without the
// prefix, which the options decide and this does not read; it is counted as
// ambiguous and applied to none. So is an application that sets two. The files
// of both are in unsure.
func nestGlobalPrefixes(ctx context.Context, reg *registry.Registry, runID int64, endpoints []registry.EndpointRow) (prefixes map[string]string, unsure map[string]bool, ambiguous int, err error) {
	boots, err := reg.JSFilesMatching(ctx, runID, `content : "setglobalprefix"`)
	if err != nil || len(boots) == 0 {
		return nil, nil, 0, err
	}
	paths, err := reg.FilePaths(ctx, runID)
	if err != nil {
		return nil, nil, 0, err
	}
	manifests := map[string]bool{}
	for _, p := range paths {
		if path.Base(p) == "package.json" {
			manifests[path.Dir(p)] = true
		}
	}
	appRoot := func(bootFile string) string {
		for d := path.Dir(bootFile); ; d = path.Dir(d) {
			if manifests[d] {
				return d
			}
			if d == "." || d == "/" || d == "" {
				break
			}
		}
		d := path.Dir(bootFile)
		if path.Base(d) == "src" {
			d = path.Dir(d)
		}
		return d
	}

	byRoot := map[string]string{}
	bad := map[string]bool{}
	for _, b := range boots {
		if capability.IsTestPath(b.Path) {
			continue
		}
		for _, m := range nestSetGlobalPrefix.FindAllStringSubmatch(b.Content, -1) {
			root := appRoot(b.Path)
			prefix := api.JSPathValue(b.Content, m[1])
			if m[2] == "," || (byRoot[root] != "" && byRoot[root] != prefix) {
				bad[root] = true
				continue
			}
			byRoot[root] = prefix
		}
	}
	for root := range bad {
		byRoot[root] = ""
		ambiguous++
	}

	out := map[string]string{}
	unsure = map[string]bool{}
	checked := map[string]bool{}
	for _, e := range endpoints {
		if checked[e.Path] {
			continue
		}
		checked[e.Path] = true
		root, prefix := "", ""
		for r, p := range byRoot {
			if (r == "." || strings.HasPrefix(e.Path, r+"/")) && len(r) >= len(root) {
				root, prefix = r, p
			}
		}
		if prefix == "" && !bad[root] {
			continue
		}
		// Only controllers: an Express or Next route in the same package is
		// not under Nest's prefix.
		content, err := reg.FileContent(ctx, runID, e.Path)
		if err != nil || !strings.Contains(content, "@Controller") {
			continue
		}
		if bad[root] {
			unsure[e.Path] = true
			continue
		}
		out[e.Path] = prefix
	}
	return out, unsure, ambiguous, nil
}
