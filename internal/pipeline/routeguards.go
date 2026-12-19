package pipeline

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/capability"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// RouteGuardStats is what the route guard pass did.
type RouteGuardStats struct {
	// Routes is how many routes have at least one guard; Guards how many
	// rows were written; Bound how many name a definition of the repository.
	Routes, Guards, Bound int
}

// LinkRouteGuards links each route to what runs before its handler:
// middleware, guards, filters, hooks and interceptors.
//
// They are declared away from the route almost everywhere: a before_action
// in the controller and its superclasses, [Authorize] on the controller
// class, $this->middleware() in a constructor with its alias in the HTTP
// kernel, permission_classes and the settings defaults, a pipe_through in the
// router scope, a group's RequireAuthorization(), app.use() above the mount,
// v1.Use() above the call that hands v1.Group("/user") to another package.
// The pass reads every one of those for the routes the run holds and writes
// one row per route and guard (registry.RouteGuard), in the order they run,
// and an EXPOSES edge to each guard the repository defines.
//
// Confidence follows the evidence, never exact: a declaration read in the
// route's own file, or the handler's own class, is high; one followed
// through a superclass, an alias, a path pattern, another function or the
// application's configuration is medium. A guard the source does not attach
// to the route is not listed: an action excluded by only:/except:, a route
// registered before the Use() call, a group the route is not on.
//
// The pass replaces its own rows every time it runs.
func LinkRouteGuards(ctx context.Context, reg *registry.Registry, runID int64) (RouteGuardStats, error) {
	var st RouteGuardStats
	eps, err := reg.EndpointReport(ctx, runID)
	if err != nil {
		return st, err
	}
	if len(eps) == 0 {
		_, err := reg.ReplaceRouteGuards(ctx, runID, nil)
		return st, err
	}
	l := &guardLinker{ctx: ctx, reg: reg, runID: runID, text: map[string]string{}, missing: map[string]bool{},
		guards: map[string]api.GuardFile{}, classFiles: map[string][]string{}, hits: map[int64][]guardHit{}}
	l.eps = eps
	l.byFileLine = map[string]map[int][]int{}
	for i, e := range eps {
		if l.byFileLine[e.FilePath] == nil {
			l.byFileLine[e.FilePath] = map[int][]int{}
		}
		l.byFileLine[e.FilePath][e.Line] = append(l.byFileLine[e.FilePath][e.Line], i)
	}
	// The application's configuration first: a DRF view's defaults and a
	// Laravel controller's aliases are read from it.
	if err := l.appGuards(); err != nil {
		return st, err
	}
	if err := l.goGuards(); err != nil {
		return st, err
	}
	if err := l.declaredGuards(); err != nil {
		return st, err
	}
	if err := l.pyLoaders(); err != nil {
		return st, err
	}
	rows, err := l.bind()
	if err != nil {
		return st, err
	}
	routes := map[int64]bool{}
	for _, r := range rows {
		routes[r.EndpointID] = true
		if r.GuardID != 0 {
			st.Bound++
		}
	}
	st.Routes, st.Guards = len(routes), len(rows)
	_, err = reg.ReplaceRouteGuards(ctx, runID, rows)
	return st, err
}

// guardHit is one guard found for one route, before it is bound.
type guardHit struct {
	decl api.GuardDecl
	// file is where the declaration is.
	file string
	conf model.Confidence
	// rank orders scopes as frameworks run them: the application's first,
	// then groups, then the controller chain (superclass first), then the
	// route's own.
	rank int
	// seq keeps discovery order inside a rank.
	seq int
	// near are files to look in first for the definition the guard names.
	near []string
	// target, when set, is the definition already known.
	target int64
}

type guardLinker struct {
	ctx        context.Context
	reg        *registry.Registry
	runID      int64
	eps        []registry.Endpoint
	byFileLine map[string]map[int][]int
	text       map[string]string
	missing    map[string]bool
	guards     map[string]api.GuardFile
	classFiles map[string][]string
	hits       map[int64][]guardHit
	seq        int

	laravel       *laravelNames
	django        map[string]api.DjangoSettings
	jsFiles       map[string]bool
	extractors    []extractorDecl
	extractorDone map[int64]bool
}

func (l *guardLinker) content(file string) (string, bool) {
	if t, ok := l.text[file]; ok {
		return t, true
	}
	if l.missing[file] || file == "" {
		return "", false
	}
	t, err := l.reg.FileContent(l.ctx, l.runID, file)
	if err != nil {
		l.missing[file] = true
		return "", false
	}
	l.text[file] = t
	return t, true
}

func (l *guardLinker) put(file, text string) { l.text[file] = text }

func (l *guardLinker) read(file string) api.GuardFile {
	if g, ok := l.guards[file]; ok {
		return g
	}
	t, _ := l.content(file)
	g := api.ReadGuards(file, []byte(t))
	l.guards[file] = g
	return g
}

func (l *guardLinker) add(ep int, d api.GuardDecl, file string, conf model.Confidence, rank int, near ...string) {
	if ep < 0 || ep >= len(l.eps) {
		return
	}
	if d.Cond != "" && conf == model.ConfidenceHigh {
		conf = model.ConfidenceMedium
	}
	l.seq++
	id := l.eps[ep].SymbolID
	l.hits[id] = append(l.hits[id], guardHit{decl: d, file: file, conf: conf, rank: rank, seq: l.seq, near: append([]string{file}, near...)})
}

const (
	rankGlobal = iota
	rankGroup
	rankController
	rankRoute
)

func rankOf(scope string) int {
	switch scope {
	case api.GuardGlobal:
		return rankGlobal
	case api.GuardGroup:
		return rankGroup
	case api.GuardController:
		return rankController
	}
	return rankRoute
}

// routePath is an endpoint's path without its method: "GET /a/b" -> "/a/b".
func routePath(sig string) (method, p string) {
	method, p, ok := strings.Cut(sig, " ")
	if !ok {
		return "", sig
	}
	return method, p
}

// handlerClass splits an endpoint's handler into the class it is a method
// of (the last segment of the owner before the method) and the method.
func handlerClass(e registry.Endpoint) (cls, method string) {
	owner := e.HandlerOwner
	if owner == "" || e.Handler == "" {
		return "", e.Handler
	}
	head, ok := strings.CutSuffix(owner, "."+e.Handler)
	if !ok {
		return "", e.Handler
	}
	if i := strings.LastIndexAny(head, ".:\\"); i >= 0 {
		head = head[i+1:]
	}
	return head, e.Handler
}

// projectRoot is the directory an application's configuration covers: the
// part of the path before "/src/" (mvc-web/src/main/...), or the file's
// directory.
func projectRoot(file string) string {
	if i := strings.Index("/"+file, "/src/"); i >= 0 {
		if i == 0 {
			return ""
		}
		return file[:i-1]
	}
	d := path.Dir(file)
	if d == "." {
		return ""
	}
	return d
}

func under(file, root string) bool {
	return root == "" || file == root || strings.HasPrefix(file, root+"/")
}

func extOf(file string) string { return strings.ToLower(path.Ext(file)) }

var jsExt = map[string]bool{".js": true, ".ts": true, ".mjs": true, ".cjs": true, ".jsx": true, ".tsx": true, ".mts": true, ".cts": true}

// ---- guards declared in the route's file and the handler's class ----

func (l *guardLinker) declaredGuards() error {
	// Route-level middleware written in the route call itself, as the
	// route reader read it, for the frameworks whose reader keeps it.
	routesOf := map[string][]api.Route{}
	for file := range l.byFileLine {
		if !jsExt[extOf(file)] {
			continue // Go's are read by goGuards; the others keep none
		}
		t, ok := l.content(file)
		if !ok {
			continue
		}
		routesOf[file] = api.Extract(file, []byte(t))
	}
	for file, routes := range routesOf {
		for _, r := range routes {
			for _, idx := range l.byFileLine[file][r.Line] {
				line := l.lineAt(file, r.Line)
				for _, mw := range r.Middlewares {
					// Only what the route call itself names: the reader also
					// folds in the file's app.use(), which appGuards reads in
					// order.
					full, ok := jsArgNaming(line, mw)
					if !ok {
						continue
					}
					l.add(idx, api.GuardDecl{Name: lastSeg(mw), Qual: jsQual(full), Written: full + " on the route", Line: r.Line, Scope: api.GuardRoute},
						file, model.ConfidenceHigh, rankRoute)
				}
			}
		}
	}

	for i, e := range l.eps {
		g := l.read(e.FilePath)
		method, rp := routePath(e.Signature)
		lineText := ""
		if t, ok := l.content(e.FilePath); ok {
			lines := strings.Split(t, "\n")
			if e.Line >= 1 && e.Line <= len(lines) {
				lineText = lines[e.Line-1]
			}
		}
		for _, d := range g.Decls {
			if !l.routeFileApplies(d, e, method, rp, lineText) {
				continue
			}
			l.add(i, d, e.FilePath, model.ConfidenceHigh, rankOf(d.Scope))
		}
		if d, ok := l.optionRoute(g, e); ok {
			l.add(i, d, e.FilePath, model.ConfidenceHigh, rankRoute)
		}
		l.controllerGuards(i, e)
	}
	return nil
}

func lastSeg(s string) string {
	s = strings.TrimSpace(s)
	if j := strings.IndexAny(s, "(<"); j >= 0 {
		s = s[:j]
	}
	if j := strings.LastIndex(s, "."); j >= 0 {
		s = s[j+1:]
	}
	return s
}

// routeFileApplies reports whether a declaration in a route's own file
// covers the route.
func (l *guardLinker) routeFileApplies(d api.GuardDecl, e registry.Endpoint, method, rp, lineText string) bool {
	if d.Class != "" || d.Method != "" {
		return false // a controller's or a method's: controllerGuards
	}
	if d.Var == "option" || d.Skip {
		return false
	}
	switch {
	case strings.HasPrefix(d.Pattern, "path:") || strings.HasPrefix(d.Pattern, "class:") || strings.HasPrefix(d.Pattern, "file:") ||
		strings.HasPrefix(d.Pattern, "extractor:") || strings.HasPrefix(d.Pattern, "inherit:"):
		return false // read by appGuards against every route
	case d.Scope == api.GuardGlobal && (d.Var == "actix" || d.Var == "axum"):
		return false // appGuards
	}
	if d.Scope == api.GuardGlobal && extOf(e.FilePath) == ".kt" || d.Scope == api.GuardGlobal && (extOf(e.FilePath) == ".java" || extOf(e.FilePath) == ".cs") {
		return false // application configuration: appGuards
	}
	if d.From > 0 && (e.Line < d.From || e.Line > d.To) {
		return false
	}
	if d.Scope == api.GuardRoute && d.From > 0 && e.Line != d.From {
		return false
	}
	if d.Scope == api.GuardRoute && d.From == 0 && d.Pattern == "" {
		return false
	}
	if d.Pattern != "" {
		if !api.RoutePathMatches(d.Pattern, rp) {
			return false
		}
	}
	if d.Var != "" && d.Var != "fastify" {
		if extOf(e.FilePath) == ".cs" {
			if v := api.CSharpRouteVar(lineText); v == "" || !l.csGroupCovers(e.FilePath, d.Var, v) {
				return false
			}
		} else if extOf(e.FilePath) == ".py" && !strings.Contains(lineText, d.Var+".") {
			return false
		}
	}
	return true
}

// csGroupCovers reports whether a minimal-API route mapped on variable v is
// on group, directly or through groups made from it.
func (l *guardLinker) csGroupCovers(file, group, v string) bool {
	if v == group {
		return true
	}
	g := l.read(file)
	for depth := 0; depth < 6; depth++ {
		parent := ""
		for _, d := range g.Decls {
			if d.Var == v && strings.HasPrefix(d.Pattern, "inherit:") {
				parent = strings.TrimPrefix(d.Pattern, "inherit:")
			}
		}
		if parent == "" {
			return false
		}
		if parent == group {
			return true
		}
		v = parent
	}
	return false
}

// optionRoute is a Fastify route option (onRequest: csrfProtection) of the
// route declared nearest above it.
func (l *guardLinker) optionRoute(g api.GuardFile, e registry.Endpoint) (api.GuardDecl, bool) {
	for _, d := range g.Decls {
		if d.Var != "option" || d.Line < e.Line || d.Line > e.Line+60 {
			continue
		}
		nearer := false
		for line := range l.byFileLine[e.FilePath] {
			if line > e.Line && line <= d.Line {
				nearer = true
			}
		}
		if !nearer {
			return d, true
		}
	}
	return api.GuardDecl{}, false
}

// controllerGuards adds what the handler's class and its superclasses
// declare, superclass first, and what the handler method itself carries.
func (l *guardLinker) controllerGuards(i int, e registry.Endpoint) {
	if e.HandlerPath == "" || e.Handler == "" {
		return
	}
	cls, method := handlerClass(e)
	file := e.HandlerPath
	g := l.read(file)
	// The method's own decorators (Flask, Django views, a Nest or Spring
	// method, an ASP.NET action, a Symfony action).
	for _, d := range g.Decls {
		if d.Method == method && (d.Class == cls || d.Class == "" && cls == "") && !d.Skip {
			if d.Scope == api.GuardRoute && d.Var != "option" {
				l.add(i, d, file, model.ConfidenceHigh, rankRoute, file)
			}
		}
	}
	if cls == "" {
		l.extractorGuards(i, e)
		return
	}
	type frame struct {
		file string
		cls  string
	}
	var chain []frame
	seen := map[string]bool{}
	cur := frame{file, cls}
	for depth := 0; depth < 8 && cur.cls != "" && !seen[cur.file+":"+cur.cls]; depth++ {
		seen[cur.file+":"+cur.cls] = true
		chain = append(chain, cur)
		span, ok := l.read(cur.file).Class(cur.cls)
		if !ok || span.Super == "" {
			break
		}
		next, ok := l.classFile(span.Super, cur.file)
		if !ok {
			break
		}
		cur = frame{next, span.Super}
	}
	// Superclass first: Rails, Laravel and Spring run inherited callbacks
	// before the subclass's own.
	var decls []guardHit
	skipped := map[string]bool{}
	overridden := map[string]bool{}
	for k := len(chain) - 1; k >= 0; k-- {
		fr := chain[k]
		conf := model.ConfidenceHigh
		if k > 0 {
			conf = model.ConfidenceMedium
		}
		for _, d := range l.read(fr.file).Decls {
			if d.Class != fr.cls || d.Scope != api.GuardController {
				continue
			}
			if !actionCovered(d, method) {
				continue
			}
			if d.Skip {
				skipped[d.Name] = true
				// A skip in a subclass removes what a superclass declared.
				var kept []guardHit
				for _, h := range decls {
					if h.decl.Name != d.Name {
						kept = append(kept, h)
					}
				}
				decls = kept
				continue
			}
			if strings.HasPrefix(d.Pattern, "attr:") {
				// A subclass's permission_classes replaces its base's.
				attr := d.Pattern
				if !overridden[attr+"@"+fr.cls] {
					var kept []guardHit
					for _, h := range decls {
						if h.decl.Pattern != attr {
							kept = append(kept, h)
						}
					}
					decls = kept
					overridden[attr+"@"+fr.cls] = true
				}
			}
			decls = append(decls, guardHit{decl: d, file: fr.file, conf: conf})
		}
	}
	for _, h := range decls {
		near := []string{h.file}
		for _, fr := range chain {
			near = append(near, fr.file)
		}
		l.add(i, h.decl, h.file, h.conf, rankController, near...)
	}
	// [AllowAnonymous] on the action removes the controller's [Authorize].
	for _, d := range g.Decls {
		if d.Skip && d.Method == method && d.Class == cls {
			id := l.eps[i].SymbolID
			var kept []guardHit
			for _, h := range l.hits[id] {
				if h.decl.Name != d.Name || h.rank == rankGlobal {
					kept = append(kept, h)
				}
			}
			l.hits[id] = kept
		}
	}
	_ = skipped
	l.drfDefaults(i, e, chain[0].file, cls, decls)
}

// actionCovered applies only: and except: to an action.
func actionCovered(d api.GuardDecl, action string) bool {
	if len(d.Only) > 0 {
		found := false
		for _, a := range d.Only {
			if a == action {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	for _, a := range d.Except {
		if a == action {
			return false
		}
	}
	return true
}

// classFile finds the file declaring class name: the file asking, the
// same directory, or the only one in the repository.
func (l *guardLinker) classFile(name, from string) (string, bool) {
	if _, ok := l.read(from).Class(name); ok {
		return from, true
	}
	files, ok := l.classFiles[name]
	if !ok {
		defs, err := l.reg.DefinitionsNamed(l.ctx, l.runID, []string{name})
		if err == nil {
			for _, d := range defs[name] {
				if d.Kind == model.KindClass || d.Kind == model.KindInterface {
					files = append(files, d.Path)
				}
			}
		}
		l.classFiles[name] = files
	}
	var same []string
	for _, f := range files {
		if path.Dir(f) == path.Dir(from) {
			same = append(same, f)
		}
	}
	if len(same) == 1 {
		return same[0], true
	}
	var lang []string
	for _, f := range files {
		if extOf(f) == extOf(from) {
			lang = append(lang, f)
		}
	}
	if len(lang) == 1 {
		return lang[0], true
	}
	return "", false
}

// ---- Go: Use, Group(.., mw), With, gRPC interceptors ----

func (l *guardLinker) goGuards() error {
	hasGo, hasProto := false, false
	for _, e := range l.eps {
		switch extOf(e.FilePath) {
		case ".go":
			hasGo = true
		case ".proto":
			hasProto = true
		}
	}
	if !hasGo && !hasProto {
		return nil
	}
	files, err := l.reg.GoRouterFiles(l.ctx, l.runID)
	if err != nil {
		return err
	}
	if hasProto {
		more, err := l.reg.FilesMatchingSuffix(l.ctx, l.runID, `content : "UnaryInterceptor" OR content : "StreamInterceptor" OR content : "ChainUnaryInterceptor" OR content : "ChainStreamInterceptor"`, []string{".go"})
		if err != nil {
			return err
		}
		files = append(files, more...)
	}
	modules := map[string]string{}
	routers := map[string]api.GoRouterFile{}
	gg := map[string]api.GoGuardFile{}
	var paths []string
	for _, f := range files {
		if path.Base(f.Path) == "go.mod" {
			if mod := api.GoModulePath(f.Content); mod != "" {
				modules[mod] = path.Dir(f.Path)
			}
			continue
		}
		if !strings.HasSuffix(f.Path, ".go") || capability.IsTestPath(f.Path) {
			continue
		}
		if _, dup := routers[f.Path]; dup {
			continue
		}
		l.put(f.Path, f.Content)
		routers[f.Path] = api.GoRouters([]byte(f.Content))
		gg[f.Path] = api.GoGuards([]byte(f.Content))
		paths = append(paths, f.Path)
	}
	sort.Strings(paths)
	if hasProto {
		l.grpcGuards(paths, gg)
	}

	type fnKey struct{ dir, name string }
	type fnAt struct {
		file string
		key  string
	}
	funcs := map[fnKey]fnAt{}
	byName := map[string][]fnKey{}
	fnObjs := map[fnKey]*api.GoRouterFunc{}
	for _, p := range paths {
		for key, fn := range routers[p].Funcs {
			k := fnKey{path.Dir(p), key}
			if _, dup := funcs[k]; !dup {
				byName[fn.Name] = append(byName[fn.Name], k)
			}
			funcs[k] = fnAt{p, key}
			fnObjs[k] = fn
		}
	}
	resolveCall := func(file, qual, name string) (fnKey, bool) {
		f := routers[file]
		dir := path.Dir(file)
		if qual == "" {
			k := fnKey{dir, name}
			_, ok := funcs[k]
			return k, ok
		}
		if imp, ok := f.Imports[qual]; ok {
			d, ok := api.GoPackageDir(imp, modules)
			if !ok {
				return fnKey{}, false
			}
			k := fnKey{d, name}
			_, ok = funcs[k]
			return k, ok
		}
		k, ok := pickMethod(byName[name], fnObjs, qual)
		return k, ok
	}

	// A guard as it reaches a route: the use and where it is declared.
	type use struct {
		u    api.GoRouterUse
		file string
		arg  string
		// via says it came from another function.
		via   bool
		scope string
	}
	// incoming: calls handing a router to a function.
	type call struct {
		file, caller string
		c            api.GoRouterCall
	}
	incoming := map[fnKey][]call{}
	mounts := map[fnKey][]call{}
	for _, p := range paths {
		f := routers[p]
		for key, fn := range f.Funcs {
			for _, c := range fn.Calls {
				k, ok := resolveCall(p, c.Qual, c.Func)
				if !ok || k == (fnKey{path.Dir(p), key}) {
					continue
				}
				if c.Mounted {
					mounts[k] = append(mounts[k], call{p, key, c})
				} else {
					incoming[k] = append(incoming[k], call{p, key, c})
				}
			}
		}
	}
	// scopeOf labels a use where it is declared: on a router the function
	// builds for itself, the application's; on one it is handed or returns
	// for a mount, a group's.
	scopeOf := func(file, fn string, u api.GoRouterUse) string {
		fo := routers[file].Funcs[fn]
		k := fnKey{path.Dir(file), fn}
		if u.Var.Prefix != "" || u.Written != "gin.Default()" && strings.Contains(u.Written, "Group") {
			return api.GuardGroup
		}
		if fo != nil && (u.Var.Root == fo.Param || u.Var.Root == fo.Returns && len(mounts[k]) > 0) {
			return api.GuardGroup
		}
		return api.GuardGlobal
	}

	covers := func(on, v api.GoRouterVar) bool {
		if on.Root != v.Root {
			return false
		}
		a, b := strings.TrimSuffix(on.Prefix, "/"), strings.TrimSuffix(v.Prefix, "/")
		return a == "" || a == b || strings.HasPrefix(b, a+"/")
	}

	var guardsAt func(file, fn string, v api.GoRouterVar, line int, depth int) []use
	guardsAt = func(file, fn string, v api.GoRouterVar, line int, depth int) []use {
		if depth > 6 {
			return nil
		}
		var out []use
		fo := routers[file].Funcs[fn]
		k := fnKey{path.Dir(file), fn}
		// What the router was handed with.
		if fo != nil && fo.Param != "" && v.Root == fo.Param {
			for _, c := range incoming[k] {
				for _, u := range guardsAt(c.file, c.caller, c.c.Arg, c.c.Line, depth+1) {
					u.via = true
					out = append(out, u)
				}
			}
		}
		// What the router it returns is mounted under: r.Mount("/x", f()).
		if fo != nil && fo.Returns != "" && v.Root == fo.Returns {
			for _, c := range mounts[k] {
				for _, u := range guardsAt(c.file, c.caller, c.c.Arg, c.c.Line, depth+1) {
					u.via = true
					out = append(out, u)
				}
			}
		}
		// What the router was made with: e := router.New().
		for _, in := range gg[file].Inits[fn] {
			if in.Var != v.Root || in.Line >= line {
				continue
			}
			ck, ok := resolveCall(file, in.Qual, in.Func)
			if !ok {
				continue
			}
			callee := fnObjs[ck]
			if callee == nil || callee.Returns == "" {
				continue
			}
			at := funcs[ck]
			for _, u := range gg[at.file].Uses[at.key] {
				if u.Var.Root == callee.Returns && u.Var.Prefix == "" {
					for _, a := range u.Args {
						out = append(out, use{u: u, file: at.file, arg: a, via: true, scope: api.GuardGlobal})
					}
				}
			}
		}
		for _, u := range gg[file].Uses[fn] {
			if u.Line >= line || !covers(u.Var, v) {
				continue
			}
			for _, a := range u.Args {
				out = append(out, use{u: u, file: file, arg: a, scope: scopeOf(file, fn, u)})
			}
		}
		return out
	}

	for _, p := range paths {
		f := routers[p]
		lines := l.byFileLine[p]
		if len(lines) == 0 {
			continue
		}
		for line, site := range f.Routes {
			idxs := lines[line]
			if len(idxs) == 0 {
				continue
			}
			for _, u := range guardsAt(p, site.Func, site.Var, line, 0) {
				name, qual := goGuardName(u.arg, gg[u.file].Locals, u.u, routers[u.file].Funcs)
				conf := model.ConfidenceHigh
				if u.via {
					conf = model.ConfidenceMedium
				}
				d := api.GuardDecl{Name: name, Qual: qual, Written: u.u.Written, Line: u.u.Line, Scope: u.scope}
				for _, idx := range idxs {
					l.add(idx, d, u.file, conf, rankOf(d.Scope), l.goPackageFiles(u.file, qual, routers[u.file].Imports, modules)...)
				}
			}
		}
		// Route-level: chi r.With(mw).Get(...) as the route reader read it.
		for _, r := range api.Extract(p, []byte(l.text[p])) {
			for _, idx := range lines[r.Line] {
				for _, mw := range r.Middlewares {
					qual := ""
					if strings.Contains(mw, ".") {
						qual = mw[:strings.LastIndex(mw, ".")]
					}
					if isUsed(l.hits[l.eps[idx].SymbolID], lastSeg(mw)) {
						continue
					}
					l.add(idx, api.GuardDecl{Name: lastSeg(mw), Qual: qual, Written: "With(" + mw + ") on the route", Line: r.Line, Scope: api.GuardRoute},
						p, model.ConfidenceHigh, rankRoute)
				}
			}
		}
	}
	return nil
}

func isUsed(hs []guardHit, name string) bool {
	for _, h := range hs {
		if h.decl.Name == name {
			return true
		}
	}
	return false
}

var goCallHead = relazy.New(`^(?:(\w+)\s*\.\s*)?(\w+)\s*(?:\(|$)`)

// goGuardName is the function a middleware argument names: the call's
// function (users.AuthMiddleware(true)), a local the function assigned
// (jwtMiddleware := middleware.JWT(key)), or the name itself.
func goGuardName(arg string, locals map[string]map[string]string, u api.GoRouterUse, _ map[string]*api.GoRouterFunc) (name, qual string) {
	arg = strings.TrimSpace(arg)
	for _, fnLocals := range locals {
		if v, ok := fnLocals[arg]; ok && !strings.Contains(arg, ".") {
			arg = v
			break
		}
	}
	if m := goCallHead.FindStringSubmatch(arg); m != nil {
		return m[2], m[1]
	}
	return lastSeg(arg), ""
}

// goPackageFiles lists where a qualified Go name may be defined: the files
// of the package the qualifier imports, or the file's own package.
func (l *guardLinker) goPackageFiles(file, qual string, imports map[string]string, modules map[string]string) []string {
	dir := path.Dir(file)
	if qual != "" {
		imp, ok := imports[qual]
		if !ok {
			return nil
		}
		d, ok := api.GoPackageDir(imp, modules)
		if !ok {
			return []string{"external:" + imp}
		}
		dir = d
	}
	return []string{"dir:" + dir}
}

var protoStream = relazy.New(`\brpc\s+\w+\s*\(\s*stream\b|returns\s*\(\s*stream\b`)

// grpcGuards: a server built with grpc.UnaryInterceptor(f) runs f for the
// unary rpcs of every service registered on it, and StreamInterceptor for
// the streaming ones.
//
// A proto service is often registered by several programs (one main package
// each), and each server runs only its own interceptors. When the route's
// handler is bound, only the servers of the handler's package apply. When it
// is not and several programs register the service with interceptors, each
// program's are attached with scope server and named by its directory: they
// are alternatives, not one chain.
func (l *guardLinker) grpcGuards(paths []string, gg map[string]api.GoGuardFile) {
	type server struct {
		file string
		s    api.GoGRPCGuards
	}
	bySvc := map[string][]server{}
	var svcs []string
	for _, p := range paths {
		for _, s := range gg[p].GRPC {
			for _, svc := range s.Services {
				if _, seen := bySvc[svc]; !seen {
					svcs = append(svcs, svc)
				}
				bySvc[svc] = append(bySvc[svc], server{p, s})
			}
		}
	}
	for _, svc := range svcs {
		for i, e := range l.eps {
			if extOf(e.FilePath) != ".proto" {
				continue
			}
			_, rp := routePath(e.Signature)
			if !strings.HasPrefix(rp, "/"+svc+"/") {
				continue
			}
			list := bySvc[svc]
			if e.HandlerPath != "" {
				var own []server
				for _, sv := range list {
					if path.Dir(sv.file) == path.Dir(e.HandlerPath) {
						own = append(own, sv)
					}
				}
				list = own
			}
			programs := map[string]bool{}
			for _, sv := range list {
				programs[path.Dir(sv.file)] = true
			}
			stream := false
			if t, ok := l.content(e.FilePath); ok {
				lines := strings.Split(t, "\n")
				if e.Line >= 1 && e.Line <= len(lines) {
					stream = protoStream.MatchString(lines[e.Line-1])
				}
			}
			for _, sv := range list {
				for _, in := range sv.s.Interceptors {
					if in.Stream != stream {
						continue
					}
					name, qual := goGuardName(in.Name, nil, api.GoRouterUse{}, nil)
					d := api.GuardDecl{Name: name, Qual: qual,
						Written: "grpc." + in.Option + "(" + in.Name + ") on the server that registers " + svc,
						Line:    in.Line, Scope: api.GuardGlobal}
					if len(programs) > 1 {
						d.Scope = api.GuardServer
						d.Written = fmt.Sprintf("grpc.%s(%s) on the server in %s that registers %s; %d programs register %s "+
							"with interceptors of their own, and each server runs only its own",
							in.Option, in.Name, path.Dir(sv.file), svc, len(programs), svc)
					}
					l.add(i, d, sv.file, model.ConfidenceMedium, rankGlobal, "dir:"+path.Dir(sv.file))
				}
			}
		}
	}
}

func (l *guardLinker) lineAt(file string, line int) string {
	t, ok := l.content(file)
	if !ok {
		return ""
	}
	lines := strings.Split(t, "\n")
	if line < 1 || line > len(lines) {
		return ""
	}
	return lines[line-1]
}

var jsArgRe = relazy.New(`[\w$.]+`)

// jsArgNaming finds the argument of a route call that names middleware mw
// (auth.optional for "optional").
func jsArgNaming(line, mw string) (string, bool) {
	for _, tok := range jsArgRe.FindAllString(line, -1) {
		if tok == mw || strings.HasSuffix(tok, "."+mw) {
			return tok, true
		}
	}
	return "", false
}

var pyLoaderCall = relazy.New(`\b(\w+)\s*\.\s*(user_loader_callback_loader|user_lookup_loader|user_loader|token_in_blocklist_loader)\s*\(\s*(\w+)\s*\)|^\s*@(\w+)\s*\.\s*(user_loader_callback_loader|user_lookup_loader|user_loader|token_in_blocklist_loader)\b`)

// pyLoaders: Flask-JWT-Extended and Flask-Login call the user loader an
// application registers (jwt.user_loader_callback_loader(f), @login_manager.
// user_loader) for every route whose decorator asks for the current user.
func (l *guardLinker) pyLoaders() error {
	need := false
	for _, e := range l.eps {
		if extOf(e.FilePath) == ".py" {
			need = true
			break
		}
	}
	if !need {
		return nil
	}
	files, err := l.reg.FilesMatchingSuffix(l.ctx, l.runID, `content : "loader"`, []string{".py"})
	if err != nil {
		return err
	}
	var loaders []guardHit
	for _, f := range files {
		l.put(f.Path, f.Content)
		lines := strings.Split(f.Content, "\n")
		for i, line := range lines {
			m := pyLoaderCall.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			name := m[3]
			if name == "" {
				for j := i + 1; j < len(lines) && j < i+4; j++ {
					if dm := pyDefName.FindStringSubmatch(lines[j]); dm != nil {
						name = dm[1]
						break
					}
				}
			}
			if name == "" {
				continue
			}
			loaders = append(loaders, guardHit{decl: api.GuardDecl{Name: name, Written: strings.TrimSpace(line), Line: i + 1, Scope: api.GuardGlobal}, file: f.Path})
		}
	}
	if len(loaders) == 0 {
		return nil
	}
	for i, e := range l.eps {
		if extOf(e.FilePath) != ".py" {
			continue
		}
		asks := false
		for _, h := range l.hits[e.SymbolID] {
			n := strings.ToLower(h.decl.Name)
			if strings.Contains(n, "jwt_required") || strings.Contains(n, "login_required") || strings.Contains(n, "jwt_optional") || strings.Contains(n, "fresh_jwt_required") {
				asks = true
			}
		}
		if !asks {
			continue
		}
		for _, h := range loaders {
			d := h.decl
			d.Written += " (called for the current user by the route's decorator)"
			l.add(i, d, h.file, model.ConfidenceMedium, rankRoute)
		}
	}
	return nil
}

var pyDefName = relazy.New(`^\s*(?:async\s+)?def\s+(\w+)\s*\(`)
