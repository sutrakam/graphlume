package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ---------------------------------------------------------------- Koa
//
// @koa/router (and the older koa-router) share Express's call shape,
// `router.get('/x', handler)`, so extractExpress already reads them — and
// labelled them Express, without the router's prefix. Once the file is proven
// to import a Koa router, its routes are relabelled Koa and prefixed by
// `new Router({ prefix: '/x' })` or `router.prefix('/x')`, and never reported
// twice. A named route, `router.get('user', '/users/:id', h)`, takes its path
// from the second argument (expressRouteCalls). The prefixes are composed with
// those of the routers it is mounted on by jsOwnPrefixes and jsInFilePrefixes.
//
// A router mounted on a Koa app in the same file (`new Koa()`) has every
// prefix in view: ConfidenceHigh. A router exported for mounting elsewhere
// may sit under a prefix this file does not show: ConfidenceMedium.

var (
	koaRouterImport = relazy.New(`['"](?:@koa/router|koa-router)['"]`)
	koaMountImport  = relazy.New(`['"]koa-mount['"]`)
	koaApp          = relazy.New(`\bnew\s+Koa\s*\(`)
)

func extractKoa(lines []string) []Route {
	src := strings.Join(lines, "\n")
	if !koaRouterImport.MatchString(src) {
		return nil
	}
	conf := model.ConfidenceMedium
	if koaApp.MatchString(src) {
		conf = model.ConfidenceHigh
	}
	var out []Route
	for _, r := range expressRoutes(lines, func(p string) bool { return strings.HasPrefix(p, "/") }) {
		r.Framework = FrameworkKoa
		r.Confidence = conf
		out = append(out, r)
	}
	if !strings.Contains(src, ".register(") {
		return out
	}
	// router.register('/x', ['GET', 'POST'], h).
	v := newCodeView(src, scanJS)
	consts := readConsts(v)
	prefixes := ExpressRouters([]byte(src)).Prefixes
	for _, c := range v.allCalls() {
		if c.Name != "register" || c.RecvStart >= c.NameStart || len(c.Args) < 3 || v.code[c.Args[1].Start] != '[' {
			continue
		}
		for _, p := range consts.pathList(v.arg(c.Args[0])) {
			for _, method := range consts.pathList(v.arg(c.Args[1])) {
				verb := strings.ToUpper(method.val)
				if !method.full || !httpMethods[verb] {
					continue
				}
				r := Route{Method: verb, Path: joinRoutePath(prefixes[lastIdent(v.recv(c))], p.val), Framework: FrameworkKoa,
					Line: v.line(c.NameStart), Confidence: conf,
					Unresolved: unreadNote(readPath{full: true}, p, readPath{full: true})}
				var in inlineAt
				r.Handler, in = expressHandler(v, c.Args[2], 2)
				r.setInline(in)
				out = append(out, r)
			}
		}
	}
	return out
}
