package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ---------------------------------------------------------------- hapi
//
// hapi declares routes as configuration objects: `server.route({ method,
// path, handler })`, or an array of them. The file must import a @hapi
// package; a route without a path or a literal method is not reported, and
// method '*' is every method (ANY).
//
// A file that creates the server (`Hapi.server(...)`) has every prefix in
// view: ConfidenceHigh. A plugin's routes are registered with a
// `routes: { prefix }` option chosen where the plugin is registered:
// ConfidenceMedium.

var (
	hapiImport = relazy.New(`['"](?:@hapi/[\w-]+|hapi)['"]`)
	hapiServer = relazy.New(`\bHapi\s*\.\s*server\s*\(|\bnew\s+Hapi\s*\.\s*Server\s*\(`)
	hapiMethod = relazy.New(`^(?:\[([^\]]*)\]|['"]([\w*]+)['"])`)
	hapiHandle = relazy.New(`^([A-Za-z_$][\w$.]*)`)
)

func extractHapi(lines []string) []Route {
	src := strings.Join(lines, "\n")
	if !hapiImport.MatchString(src) {
		return nil
	}
	conf := model.ConfidenceMedium
	if hapiServer.MatchString(src) {
		conf = model.ConfidenceHigh
	}
	v := newCodeView(src, scanJS)
	consts := readConsts(v)
	plugins := ExpressRouters([]byte(src)).plugins
	var out []Route
	for _, c := range v.allCalls() {
		if c.Name != "route" || c.RecvStart >= c.NameStart || len(c.Args) != 1 {
			continue
		}
		objs := c.Args
		if a := c.Args[0]; v.code[a.Start] == '[' {
			objs = v.splitArgs(a.Start+1, a.End-1)
		}
		for _, o := range objs {
			if v.code[o.Start] == '{' {
				out = append(out, hapiRoutes(v, o, conf, plugins.prefix(c.NameStart), consts)...)
			}
		}
	}
	return out
}

// hapiRoutes reads one route object; prefix is that of the plugin it is in.
func hapiRoutes(v *codeView, obj scanArg, conf model.Confidence, prefix string, consts *constSet) []Route {
	expr, hasPath := jsObjectValue(v, obj, "path")
	written, _ := jsObjectValue(v, obj, "method")
	mm := hapiMethod.FindStringSubmatch(written)
	if !hasPath || mm == nil {
		return nil
	}
	p := consts.path(expr)
	methods := mm[2:3]
	if mm[1] != "" {
		methods = nil
		for _, q := range quotedString.FindAllStringSubmatch(strings.ReplaceAll(mm[1], "'", `"`), -1) {
			methods = append(methods, q[1])
		}
	}
	handler := ""
	by, ok := jsObjectValue(v, obj, "handler")
	for _, key := range []string{"options", "config"} {
		if in, has := jsObjectArg(v, obj, key); has && !ok {
			by, ok = jsObjectValue(v, in, "handler")
		}
	}
	if hm := hapiHandle.FindStringSubmatch(by); hm != nil && hm[1] != "async" && hm[1] != "function" {
		handler = lastIdent(hm[1])
	}
	var out []Route
	for _, m := range methods {
		verb := strings.ToUpper(m)
		if verb == "*" {
			verb = ""
		} else if !httpMethods[verb] {
			continue
		}
		out = append(out, Route{
			Method: verb, Path: joinRoutePath(prefix, p.val), Handler: handler,
			Unresolved: unreadNote(readPath{full: true}, p, readPath{full: true}),
			Framework:  FrameworkHapi, Line: v.line(obj.Start), Confidence: conf,
		})
	}
	return out
}
