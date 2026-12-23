package pipeline

import (
	"github.com/sutrakam/graphlume/internal/relazy"
	"path"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// appGuards adds what an application's configuration runs before every
// route, or before the routes a pattern names: the Laravel HTTP kernel and
// the provider that loads a routes file, Django's MIDDLEWARE, Spring's
// interceptor registry, ASP.NET's global filters and middleware, Nest's
// consumer.apply().forRoutes() and useGlobal*, Express and Koa app.use()
// above the mount, Ktor install(), Actix wrap(), Axum layer(), Next.js's
// root middleware.
func (l *guardLinker) appGuards() error {
	langs := map[string]bool{}
	for _, e := range l.eps {
		langs[extOf(e.FilePath)] = true
		if e.HandlerPath != "" {
			langs[extOf(e.HandlerPath)] = true
		}
	}
	steps := []struct {
		on  bool
		run func() error
	}{
		{langs[".php"], l.laravelApp},
		{langs[".py"], l.djangoApp},
		{langs[".java"] || langs[".kt"], l.springApp},
		{langs[".kt"], l.ktorApp},
		{langs[".cs"], l.aspnetApp},
		{langs[".ts"] || langs[".js"] || langs[".tsx"] || langs[".jsx"] || langs[".mjs"] || langs[".cjs"], l.jsApp},
		{langs[".rs"], l.rustApp},
	}
	for _, s := range steps {
		if s.on {
			if err := s.run(); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---- Laravel ----

// laravel holds the kernel's names, read once.
type laravelNames struct {
	kernelFile string
	k          api.LaravelKernel
}

func (l *guardLinker) laravelApp() error {
	files, err := l.reg.FilesMatchingSuffix(l.ctx, l.runID,
		`content : "middlewareGroups" OR content : "routeMiddleware" OR content : "middlewareAliases" OR (content : "base" AND content : "path" AND content : "middleware")`,
		[]string{".php"})
	if err != nil {
		return err
	}
	for _, f := range files {
		l.put(f.Path, f.Content)
		if strings.Contains(f.Content, "middlewareGroups") || strings.Contains(f.Content, "routeMiddleware") || strings.Contains(f.Content, "middlewareAliases") {
			k := api.ReadLaravelKernel(f.Content)
			if len(k.Aliases) > 0 || len(k.Groups) > 0 || len(k.Global) > 0 {
				l.laravel = &laravelNames{kernelFile: f.Path, k: k}
			}
		}
	}
	for _, f := range files {
		g := l.read(f.Path)
		for _, d := range g.Decls {
			target, ok := strings.CutPrefix(d.Pattern, "file:")
			if !ok {
				continue
			}
			for i, e := range l.eps {
				if e.FilePath == target || strings.HasSuffix(e.FilePath, "/"+target) {
					l.add(i, d, f.Path, model.ConfidenceMedium, rankGroup)
				}
			}
		}
	}
	if l.laravel != nil {
		root := projectRoot(path.Dir(path.Dir(path.Dir(l.laravel.kernelFile)))) // app/Http/Kernel.php -> the app
		_ = root
		for i, e := range l.eps {
			if extOf(e.FilePath) != ".php" {
				continue
			}
			for _, d := range l.laravel.k.Global {
				l.add(i, d, l.laravel.kernelFile, model.ConfidenceMedium, rankGlobal)
			}
		}
	}
	return nil
}

// laravelExpand turns a middleware name a Laravel route or controller
// gives into what runs: a group into its members, an alias into its class.
func (l *guardLinker) laravelExpand(h guardHit) []guardHit {
	if l.laravel == nil || extOf(h.file) != ".php" {
		return []guardHit{h}
	}
	name, _, _ := strings.Cut(h.decl.Name, ":") // throttle:60,1
	if members, ok := l.laravel.k.Groups[name]; ok && h.decl.Class == "" {
		var out []guardHit
		for _, m := range members {
			mh := h
			mh.decl.Name = m.Name
			mh.decl.Written = h.decl.Written + " → '" + name + "' group: " + m.Written
			mh.conf = model.ConfidenceMedium
			mh.near = append([]string{l.laravel.kernelFile}, h.near...)
			out = append(out, l.laravelAlias(mh)...)
		}
		return out
	}
	return l.laravelAlias(h)
}

func (l *guardLinker) laravelAlias(h guardHit) []guardHit {
	name, _, _ := strings.Cut(h.decl.Name, ":")
	if cls, ok := l.laravel.k.Aliases[name]; ok {
		h.decl.Written += " → " + cls + " (alias '" + name + "' in " + path.Base(l.laravel.kernelFile) + ")"
		h.decl.Name = cls
		h.conf = model.ConfidenceMedium
		h.near = append(h.near, l.laravel.kernelFile)
	}
	return []guardHit{h}
}

// ---- Django and DRF ----

func (l *guardLinker) djangoApp() error {
	files, err := l.reg.FilesMatchingSuffix(l.ctx, l.runID, `content : "MIDDLEWARE" OR content : "REST FRAMEWORK"`, []string{".py"})
	if err != nil {
		return err
	}
	for _, f := range files {
		s := api.ReadDjangoSettings(f.Content)
		if len(s.Middleware) == 0 && len(s.Defaults) == 0 {
			continue
		}
		l.put(f.Path, f.Content)
		root := path.Dir(path.Dir(f.Path)) // conduit/settings.py serves the project around it
		if root == "." {
			root = ""
		}
		if l.django == nil {
			l.django = map[string]api.DjangoSettings{}
		}
		l.django[f.Path] = s
		for i, e := range l.eps {
			if extOf(e.FilePath) != ".py" || !under(e.FilePath, root) || !l.isDjangoRoute(e) {
				continue
			}
			for _, d := range s.Middleware {
				l.add(i, d, f.Path, model.ConfidenceMedium, rankGlobal)
			}
		}
	}
	return nil
}

// isDjangoRoute: a route a urlconf declares (path(), re_path(), url(), a
// DRF router), not a Flask or FastAPI one.
func (l *guardLinker) isDjangoRoute(e registry.Endpoint) bool {
	t, ok := l.content(e.FilePath)
	if !ok {
		return false
	}
	return strings.Contains(t, "urlpatterns") || strings.Contains(t, "DefaultRouter") || strings.Contains(t, "SimpleRouter")
}

// drfDefaults adds REST_FRAMEWORK's default authentication and permission
// classes to a DRF view's route, unless the view or a base it inherits from
// sets its own.
func (l *guardLinker) drfDefaults(i int, e registry.Endpoint, file, cls string, own []guardHit) {
	if extOf(file) != ".py" || len(l.django) == 0 {
		return
	}
	t, _ := l.content(file)
	if !strings.Contains(t, "rest_framework") {
		return
	}
	set := map[string]bool{}
	for _, h := range own {
		if a, ok := strings.CutPrefix(h.decl.Pattern, "attr:"); ok {
			set[a] = true
		}
	}
	keys := make([]string, 0, len(l.django))
	for k := range l.django {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, sf := range keys {
		s := l.django[sf]
		for _, attr := range []string{"authentication_classes", "permission_classes", "throttle_classes"} {
			if set[attr] {
				continue
			}
			for _, d := range s.Defaults[attr] {
				d.Scope = api.GuardGlobal
				d.Written += " (REST_FRAMEWORK default for " + attr + ")"
				l.add(i, d, sf, model.ConfidenceMedium, rankGlobal)
			}
		}
	}
	_ = cls
}

// ---- Spring ----

func (l *guardLinker) springApp() error {
	files, err := l.reg.FilesMatchingSuffix(l.ctx, l.runID, `content : "addInterceptor"`, []string{".java", ".kt"})
	if err != nil {
		return err
	}
	for _, f := range files {
		l.put(f.Path, f.Content)
		root := projectRoot(f.Path)
		for _, d := range l.read(f.Path).Decls {
			if d.Scope != api.GuardGlobal {
				continue
			}
			for i, e := range l.eps {
				x := extOf(e.FilePath)
				if x != ".java" && x != ".kt" || !under(e.FilePath, root) {
					continue
				}
				if d.Pattern != "" {
					_, rp := routePath(e.Signature)
					if !springPathMatch(d.Pattern, rp) {
						continue
					}
				}
				l.add(i, d, f.Path, model.ConfidenceMedium, rankGlobal)
			}
		}
	}
	return nil
}

func springPathMatch(pattern, route string) bool {
	if strings.HasSuffix(pattern, "/**") {
		base := strings.TrimSuffix(pattern, "/**")
		return route == base || strings.HasPrefix(route, base+"/")
	}
	return api.RoutePathMatches(strings.ReplaceAll(pattern, "/*", "/{}"), route)
}

// ---- Ktor ----

func (l *guardLinker) ktorApp() error {
	files, err := l.reg.FilesMatchingSuffix(l.ctx, l.runID, `content : "install" AND content : "Application"`, []string{".kt"})
	if err != nil {
		return err
	}
	for _, f := range files {
		l.put(f.Path, f.Content)
		root := projectRoot(f.Path)
		for _, d := range l.read(f.Path).Decls {
			if d.Scope != api.GuardGlobal || d.Name == "" {
				continue
			}
			for i, e := range l.eps {
				if extOf(e.FilePath) == ".kt" && under(e.FilePath, root) {
					l.add(i, d, f.Path, model.ConfidenceMedium, rankGlobal)
				}
			}
		}
	}
	return nil
}

// ---- ASP.NET Core ----

func (l *guardLinker) aspnetApp() error {
	files, err := l.reg.FilesMatchingSuffix(l.ctx, l.runID,
		`content : "Filters" OR content : "UseMiddleware" OR content : "UseAuthentication" OR content : "UseAuthorization"`, []string{".cs"})
	if err != nil {
		return err
	}
	for _, f := range files {
		l.put(f.Path, f.Content)
		root := path.Dir(f.Path)
		if root == "." {
			root = ""
		}
		var global []api.GuardDecl
		for _, d := range l.read(f.Path).Decls {
			if d.Scope == api.GuardGlobal {
				global = append(global, d)
			}
		}
		if len(global) == 0 {
			continue
		}
		for i, e := range l.eps {
			if extOf(e.FilePath) != ".cs" || !under(e.FilePath, root) {
				continue
			}
			for _, d := range global {
				// MVC filters run for controller actions only.
				if strings.Contains(d.Written, "Filters") && l.isMinimalAPI(e) {
					continue
				}
				l.add(i, d, f.Path, model.ConfidenceMedium, rankGlobal)
			}
		}
	}
	return nil
}

func (l *guardLinker) isMinimalAPI(e registry.Endpoint) bool {
	t, ok := l.content(e.FilePath)
	if !ok {
		return false
	}
	lines := strings.Split(t, "\n")
	return e.Line >= 1 && e.Line <= len(lines) && api.CSharpRouteVar(lines[e.Line-1]) != ""
}

// ---- JavaScript and TypeScript: Nest, Express, Koa, Next.js ----

var (
	jsAppMake   = relazy.New(`\b(?:const|let|var)\s+(\w+)\s*=\s*(?:express\s*\(\s*\)|new\s+Koa\s*\(|Fastify\s*\(|fastify\s*\()`)
	jsUseStart  = relazy.New(`(?m)^\s*(\w+)\s*\.\s*use\s*\(`)
	jsRequire   = relazy.New(`\b(?:const|let|var)\s+(\w+)\s*=\s*require\s*\(\s*['"]([^'"]+)['"]\s*\)`)
	jsImportDef = relazy.New(`(?m)^\s*import\s+(?:\*\s+as\s+)?(\w+)(?:\s*,\s*\{[^}]*\})?\s+from\s+['"]([^'"]+)['"]`)
	jsImportNam = relazy.New(`(?m)^\s*import\s+(?:\w+\s*,\s*)?\{([^}]*)\}\s+from\s+['"]([^'"]+)['"]`)
	jsImportAny = relazy.New(`(?:from\s+|require\s*\(\s*|import\s*\(\s*)['"](\.[^'"]+)['"]`)
)

func (l *guardLinker) jsApp() error {
	// Nest: consumer.apply().forRoutes() and app.useGlobal*().
	nest, err := l.reg.FilesMatchingSuffix(l.ctx, l.runID, `content : "forRoutes" OR content : "useGlobalGuards" OR content : "useGlobalInterceptors"`,
		[]string{".ts", ".js"})
	if err != nil {
		return err
	}
	for _, f := range nest {
		if strings.Contains(f.Path, "/dist/") || strings.HasPrefix(f.Path, "dist/") {
			continue
		}
		l.put(f.Path, f.Content)
		for _, d := range l.read(f.Path).Decls {
			switch {
			case strings.HasPrefix(d.Pattern, "path:"):
				method, p, _ := strings.Cut(strings.TrimPrefix(d.Pattern, "path:"), " ")
				for i, e := range l.eps {
					em, rp := routePath(e.Signature)
					if !jsExt[extOf(e.FilePath)] || (method != "ANY" && method != em) || !api.RouteSuffixMatches(p, rp) && !api.RoutePathMatches(p, rp) {
						continue
					}
					l.add(i, d, f.Path, model.ConfidenceMedium, rankGroup)
				}
			case strings.HasPrefix(d.Pattern, "class:"):
				cls := strings.TrimPrefix(d.Pattern, "class:")
				for i, e := range l.eps {
					if c, _ := handlerClass(e); c == cls {
						l.add(i, d, f.Path, model.ConfidenceMedium, rankGroup)
					}
				}
			case d.Scope == api.GuardGlobal:
				for i, e := range l.eps {
					if jsExt[extOf(e.FilePath)] && under(e.FilePath, projectRoot(f.Path)) {
						l.add(i, d, f.Path, model.ConfidenceMedium, rankGlobal)
					}
				}
			}
		}
	}

	// Express and Koa: app.use(mw) above app.use(routes) runs before every
	// route the mounted router reaches.
	apps, err := l.reg.FilesMatchingSuffix(l.ctx, l.runID, `content : "express" OR content : "Koa"`, []string{".ts", ".js", ".mjs", ".cjs"})
	if err != nil {
		return err
	}
	for _, f := range apps {
		m := jsAppMake.FindStringSubmatch(f.Content)
		if m == nil || strings.Contains(f.Path, "/dist/") || strings.Contains(f.Path, "node_modules/") {
			continue
		}
		l.put(f.Path, f.Content)
		l.jsAppUses(f.Path, f.Content, m[1])
	}

	// Next.js: the root middleware and its matcher.
	mws, err := l.reg.FilesMatchingSuffix(l.ctx, l.runID, `content : "middleware" OR content : "matcher"`, []string{"middleware.ts", "middleware.js"})
	if err != nil {
		return err
	}
	for _, f := range mws {
		dir := path.Dir(f.Path)
		if dir != "." && dir != "src" && !strings.HasSuffix(dir, "/src") && !l.hasAppDir(dir) {
			continue
		}
		name, written, line, matchers := api.NextMiddleware(f.Content)
		if name == "" {
			continue
		}
		l.put(f.Path, f.Content)
		root := strings.TrimSuffix(strings.TrimSuffix(dir, "src"), "/")
		if root == "." {
			root = ""
		}
		for i, e := range l.eps {
			if !under(e.FilePath, root) || !nextRouteFile(e.FilePath) {
				continue
			}
			_, rp := routePath(e.Signature)
			ok := len(matchers) == 0
			for _, mt := range matchers {
				if api.NextMatch(mt, rp) {
					ok = true
				}
			}
			if !ok {
				continue
			}
			w := written
			if len(matchers) > 0 {
				w += " (config.matcher " + strings.Join(matchers, ", ") + ")"
			}
			l.add(i, api.GuardDecl{Name: name, Written: w, Line: line, Scope: api.GuardGlobal}, f.Path, model.ConfidenceMedium, rankGlobal)
		}
	}
	return nil
}

func (l *guardLinker) hasAppDir(dir string) bool {
	for _, e := range l.eps {
		if strings.HasPrefix(e.FilePath, strings.TrimPrefix(dir+"/app/", "./")) || strings.HasPrefix(e.FilePath, strings.TrimPrefix(dir+"/pages/", "./")) {
			return true
		}
	}
	return false
}

func nextRouteFile(p string) bool {
	return strings.HasPrefix(p, "app/") || strings.Contains(p, "/app/") || strings.HasPrefix(p, "pages/") || strings.Contains(p, "/pages/")
}

// jsAppUses reads an Express or Koa app file's app.use() calls in order.
func (l *guardLinker) jsAppUses(file, text, app string) {
	imports := jsImports(file, text)
	type mw struct {
		arg     string
		line    int
		written string
	}
	var pending []mw
	for _, loc := range jsUseStart.FindAllStringSubmatchIndex(text, -1) {
		if text[loc[2]:loc[3]] != app {
			continue
		}
		args, end := api.SplitCallArgs(text, loc[1]-1)
		if end < 0 || len(args) == 0 {
			continue
		}
		line := strings.Count(text[:loc[0]], "\n") + 1
		if strings.HasPrefix(strings.TrimSpace(text[loc[0]:loc[1]]), "//") {
			continue
		}
		written := strings.Join(strings.Fields(text[loc[2]:end]), " ")
		mounted := l.jsMounted(file, args, imports)
		if len(mounted) == 0 {
			for _, a := range args {
				if strings.HasPrefix(a, "'") || strings.HasPrefix(a, "\"") || strings.HasPrefix(a, "`") {
					continue // a path: what follows is mounted under it
				}
				pending = append(pending, mw{arg: a, line: line, written: written})
			}
			continue
		}
		// Every middleware above this mount runs before the routes it reaches.
		for i, e := range l.eps {
			if !mounted[e.FilePath] {
				continue
			}
			for _, p := range pending {
				name := lastSeg(p.arg)
				if strings.Contains(p.arg, "=>") || strings.HasPrefix(p.arg, "function") || strings.HasPrefix(p.arg, "async") {
					name = "function at line"
				}
				l.add(i, api.GuardDecl{Name: name, Qual: jsQual(p.arg), Written: p.written, Line: p.line, Scope: api.GuardGlobal},
					file, model.ConfidenceMedium, rankGlobal, jsImportFile(imports, jsRoot(p.arg)))
			}
		}
	}
}

func jsQual(a string) string {
	a = strings.TrimSpace(a)
	if i := strings.Index(a, "("); i >= 0 {
		a = a[:i]
	}
	if i := strings.LastIndex(a, "."); i >= 0 {
		return a[:i]
	}
	return ""
}

func jsRoot(a string) string {
	a = strings.TrimSpace(a)
	if i := strings.IndexAny(a, ".("); i >= 0 {
		a = a[:i]
	}
	return a
}

// jsImports maps the names a JS file binds from imports to the module they
// come from, resolved to a repository path for a relative one ("" for a
// package).
func jsImports(file, text string) map[string]string {
	out := map[string]string{}
	add := func(name, mod string) {
		if strings.HasPrefix(mod, ".") {
			out[name] = path.Clean(path.Join(path.Dir(file), mod))
		} else {
			out[name] = ""
		}
	}
	for _, m := range jsRequire.FindAllStringSubmatch(text, -1) {
		add(m[1], m[2])
	}
	for _, m := range jsImportDef.FindAllStringSubmatch(text, -1) {
		add(m[1], m[2])
	}
	for _, m := range jsImportNam.FindAllStringSubmatch(text, -1) {
		for _, n := range strings.Split(m[1], ",") {
			n = strings.TrimSpace(n)
			if _, as, ok := strings.Cut(n, " as "); ok {
				n = strings.TrimSpace(as)
			}
			if n != "" {
				add(n, m[2])
			}
		}
	}
	return out
}

func jsImportFile(imports map[string]string, name string) string {
	if p, ok := imports[name]; ok && p != "" {
		return "jsmod:" + p
	}
	return ""
}

// jsMounted returns the route files an app.use() call mounts: those its
// router argument's module reaches through relative imports. Empty when
// the call mounts no router of the repository.
func (l *guardLinker) jsMounted(file string, args []string, imports map[string]string) map[string]bool {
	var mods []string
	for _, a := range args {
		root := jsRoot(a)
		if p, ok := imports[root]; ok && p != "" {
			mods = append(mods, p)
		}
	}
	if len(mods) == 0 {
		return nil
	}
	reached := map[string]bool{}
	var walk func(mod string, depth int)
	walk = func(mod string, depth int) {
		f, ok := l.resolveJSModule(mod)
		if !ok || reached[f] || depth > 8 {
			return
		}
		reached[f] = true
		t, _ := l.content(f)
		for _, m := range jsImportAny.FindAllStringSubmatch(t, -1) {
			walk(path.Clean(path.Join(path.Dir(f), m[1])), depth+1)
		}
	}
	for _, m := range mods {
		walk(m, 0)
	}
	// Only a module that holds or reaches a route is a mount.
	routes := map[string]bool{}
	for f := range reached {
		if len(l.byFileLine[f]) > 0 {
			routes[f] = true
		}
	}
	if len(routes) == 0 {
		return nil
	}
	return routes
}

func (l *guardLinker) resolveJSModule(mod string) (string, bool) {
	if l.jsFiles == nil {
		l.jsFiles = map[string]bool{}
		paths, err := l.reg.FilePaths(l.ctx, l.runID)
		if err == nil {
			for _, p := range paths {
				if jsExt[extOf(p)] {
					l.jsFiles[p] = true
				}
			}
		}
	}
	if l.jsFiles[mod] {
		return mod, true
	}
	for _, ext := range []string{".ts", ".js", ".tsx", ".jsx", ".mjs", ".cjs"} {
		if l.jsFiles[mod+ext] {
			return mod + ext, true
		}
		if l.jsFiles[mod+"/index"+ext] {
			return mod + "/index" + ext, true
		}
	}
	return "", false
}

// ---- Rust: Actix wrap, Axum layer and extractors ----

func (l *guardLinker) rustApp() error {
	files, err := l.reg.FilesMatchingSuffix(l.ctx, l.runID, `content : "wrap" OR content : "layer" OR content : "FromRequest" OR content : "FromRequestParts"`, []string{".rs"})
	if err != nil {
		return err
	}
	for _, f := range files {
		l.put(f.Path, f.Content)
		root := projectRoot(f.Path)
		for _, d := range l.read(f.Path).Decls {
			switch {
			case strings.HasPrefix(d.Pattern, "extractor:"):
				l.extractors = append(l.extractors, extractorDecl{d, f.Path})
			case d.Scope == api.GuardGlobal:
				for i, e := range l.eps {
					if extOf(e.FilePath) == ".rs" && under(e.FilePath, root) {
						l.add(i, d, f.Path, model.ConfidenceMedium, rankGlobal)
					}
				}
			}
		}
	}
	// Extractors are matched to handlers once they are all known.
	for i, e := range l.eps {
		if extOf(e.HandlerPath) == ".rs" {
			l.extractorGuards(i, e)
		}
	}
	return nil
}

type extractorDecl struct {
	d    api.GuardDecl
	file string
}

var rsFnSig = relazy.New(`\bfn\s+(\w+)\s*(?:<[^>]*>)?\s*\(`)

// extractorGuards: an Axum handler whose parameter is a type the repository
// implements FromRequest for runs that type's from_request before its body.
func (l *guardLinker) extractorGuards(i int, e registry.Endpoint) {
	if extOf(e.HandlerPath) != ".rs" || len(l.extractors) == 0 || l.extractorDone[e.SymbolID] {
		return
	}
	if l.extractorDone == nil {
		l.extractorDone = map[int64]bool{}
	}
	l.extractorDone[e.SymbolID] = true
	t, ok := l.content(e.HandlerPath)
	if !ok {
		return
	}
	for _, m := range rsFnSig.FindAllStringSubmatchIndex(t, -1) {
		if t[m[2]:m[3]] != e.Handler {
			continue
		}
		params, _ := api.SplitCallArgs(t, m[1]-1)
		for _, p := range params {
			_, typ, ok := strings.Cut(p, ":")
			if !ok {
				continue
			}
			typ = strings.TrimSpace(typ)
			for _, x := range l.extractors {
				if typ == x.d.Class || strings.HasPrefix(typ, x.d.Class+"<") || strings.HasSuffix(typ, "::"+x.d.Class) {
					d := x.d
					d.Written = x.d.Class + "::from_request (" + strings.TrimSpace(p) + " in " + e.Handler + "; " + x.d.Written + ")"
					conf := model.ConfidenceHigh
					if x.file != e.HandlerPath {
						conf = model.ConfidenceMedium
					}
					l.add(i, d, x.file, conf, rankRoute)
				}
			}
		}
		break
	}
}
