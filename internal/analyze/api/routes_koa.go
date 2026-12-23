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
// from the second argument.
//
// A router mounted on a Koa app in the same file (`new Koa()`) has every
// prefix in view: ConfidenceHigh. A router exported for mounting elsewhere
// may sit under a prefix this file does not show: ConfidenceMedium.

var (
	koaRouterImport = relazy.New(`['"](?:@koa/router|koa-router)['"]`)
	koaRouterNew    = relazy.New(`\b(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=\s*new\s+[A-Za-z_$][\w$]*\s*\(\s*\{[^}]*\bprefix\s*:\s*['"]([^'"]*)['"]`)
	koaPrefixCall   = relazy.New(`\b([A-Za-z_$][\w$]*)\s*\.\s*prefix\s*\(\s*['"]([^'"]*)['"]\s*\)`)
	koaNamedRoute   = relazy.New(`^[A-Za-z_$][\w$.]*\s*\.\s*\w+\s*\(\s*['"][^'"]*['"]\s*,\s*['"](/[^'"]*)['"]`)
	koaApp          = relazy.New(`\bnew\s+Koa\s*\(`)
)

func extractKoa(lines []string) []Route {
	src := strings.Join(lines, "\n")
	if !koaRouterImport.MatchString(src) {
		return nil
	}
	prefixes := map[string]string{}
	for _, m := range koaRouterNew.FindAllStringSubmatch(src, -1) {
		prefixes[m[1]] = m[2]
	}
	for _, m := range koaPrefixCall.FindAllStringSubmatch(src, -1) {
		prefixes[m[1]] = m[2]
	}
	conf := model.ConfidenceMedium
	if koaApp.MatchString(src) {
		conf = model.ConfidenceHigh
	}
	receivers := ExpressRouters([]byte(src)).Receivers
	var out []Route
	for _, r := range extractExpress(lines) {
		if !strings.HasPrefix(r.Path, "/") {
			call, _ := readBalancedParen(lines, r.Line-1, 25)
			m := koaNamedRoute.FindStringSubmatch(call)
			if m == nil {
				continue
			}
			r.Path = m[1]
		}
		r.Framework = FrameworkKoa
		r.Confidence = conf
		if pfx := prefixes[receivers[r.Line]]; pfx != "" {
			r.Path = joinRoutePath(pfx, r.Path)
		}
		out = append(out, r)
	}
	return out
}
