package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Routes that JS servers declare without Express: raw node:http dispatch,
// Hono apps and Expo Router API routes.

var (
	nodeHTTPImport = relazy.New(`['"](?:node:)?https?['"]`)
	nodeHTTPPath   = relazy.New(`\b(?:pathname|url\.pathname|req\.url|request\.url|path)\s*===?\s*['"](/[^'"?]*)['"]`)
	nodeHTTPVerb   = relazy.New(`\bmethod\s*===?\s*['"]([A-Za-z]+)['"]`)

	honoImport = relazy.New(`['"](?:hono(?:/[\w-]+)?|@hono/zod-openapi)['"]`)

	expoAPIFile = relazy.New(`^(.*)\+api\.(?:ts|tsx|js|jsx|mjs)$`)
)

// extractNodeHTTP reads `req.method === 'GET' && pathname === '/x'`: the verb
// and the path must be compared on the same line, and the file must import
// node:http (or http/https), so an unrelated comparison is not a route.
func extractNodeHTTP(lines []string) []Route {
	if !nodeHTTPImport.MatchString(strings.Join(lines, "\n")) {
		return nil
	}
	var out []Route
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "//") || strings.HasPrefix(t, "*") {
			continue
		}
		pm := nodeHTTPPath.FindStringSubmatch(t)
		vm := nodeHTTPVerb.FindStringSubmatch(t)
		if pm == nil || vm == nil {
			continue
		}
		verb := strings.ToUpper(vm[1])
		if !httpMethods[verb] {
			continue
		}
		out = append(out, Route{
			Method: verb, Path: pm[1], Framework: FrameworkNodeHTTP,
			Line: i + 1, Confidence: model.ConfidenceHigh,
		})
	}
	return out
}

// extractHono reads Hono apps. The call shapes are Express's (`app.get('/x',
// handler)`), so the routes come from there once the file is proven to import
// Hono, with the prefixes `app.route('/prefix', sub)` and basePath() give
// them; `app.on('GET', '/x', h)`, whose methods and paths may each be a list,
// is read here.
func extractHono(lines []string) []Route {
	src := strings.Join(lines, "\n")
	if !honoImport.MatchString(src) {
		return nil
	}
	var out []Route
	for _, r := range extractExpress(lines) {
		r.Framework = FrameworkHono
		out = append(out, r)
	}
	if !strings.Contains(src, ".on(") && !strings.Contains(src, ".openapi(") {
		return out
	}
	v := newCodeView(src, scanJS)
	consts := readConsts(v)
	prefixes := ExpressRouters([]byte(src)).Prefixes
	out = append(out, honoOpenAPI(v, consts, prefixes)...)
	for _, c := range v.allCalls() {
		if c.Name != "on" || c.RecvStart >= c.NameStart || len(c.Args) < 3 {
			continue
		}
		for _, method := range consts.pathList(v.arg(c.Args[0])) {
			verb := strings.ToUpper(method.val)
			if !httpMethods[verb] {
				continue
			}
			for _, p := range consts.pathList(v.arg(c.Args[1])) {
				r := Route{
					Method: verb, Path: joinRoutePath(prefixes[v.recv(c)], p.val), Framework: FrameworkHono,
					Line: v.line(c.NameStart), Confidence: model.ConfidenceHigh,
					Unresolved: unreadNote(readPath{full: true}, p, readPath{full: true}),
				}
				var in inlineAt
				r.Handler, in = expressHandler(v, c.Args[len(c.Args)-1], 2)
				r.setInline(in)
				out = append(out, r)
			}
		}
	}
	return out
}

// honoOpenAPI reads @hono/zod-openapi's `app.openapi(route, handler)`, whose
// route is a createRoute({ method, path }) of the file. One defined elsewhere
// is a route all the same: its method and path are not known here.
func honoOpenAPI(v *codeView, consts *constSet, prefixes map[string]string) []Route {
	defs := map[string]scanArg{} // by variable, and by where the call is written
	at := map[int]scanArg{}
	for _, c := range v.allCalls() {
		if c.Name != "createRoute" || len(c.Args) != 1 || v.code[c.Args[0].Start] != '{' {
			continue
		}
		at[c.RecvStart] = c.Args[0]
		if name := jsAssignedTo(v, c.RecvStart); name != "" {
			defs[name] = c.Args[0]
		}
	}
	var out []Route
	for i, c := range v.allCalls() {
		if c.Name != "openapi" || c.RecvStart >= c.NameStart || len(c.Args) < 2 {
			continue
		}
		def, ok := defs[strings.TrimSpace(v.arg(c.Args[0]))]
		if !ok {
			def, ok = at[c.Args[0].Start]
		}
		path, verb, read := readPath{val: UnreadPart}, "", false
		if ok {
			if expr, has := jsObjectValue(v, def, "path"); has {
				path = consts.path(expr)
			}
			if expr, has := jsObjectValue(v, def, "method"); has {
				if m := consts.path(expr); m.full && httpMethods[strings.ToUpper(m.val)] {
					verb, read = strings.ToUpper(m.val), true
				} else if m.full {
					continue // a verb this package does not report
				}
			}
		}
		recv, _ := expressReceiverOf(v, i, nil)
		r := Route{Method: verb, Path: joinRoutePath(prefixes[recv], path.val), Framework: FrameworkHono,
			Line: v.line(c.NameStart), Confidence: model.ConfidenceHigh,
			Unresolved: unreadNote(readPath{full: true}, path, readPath{full: read})}
		var in inlineAt
		r.Handler, in = expressHandler(v, c.Args[1], 2)
		r.setInline(in)
		out = append(out, r)
	}
	return out
}

// extractExpo reads Expo Router API routes: app/**/name+api.ts exporting one
// function per verb. The path comes from the directories and the file name.
func extractExpo(path string, lines []string) []Route {
	segs := strings.Split(strings.ReplaceAll(path, `\`, "/"), "/")
	m := expoAPIFile.FindStringSubmatch(segs[len(segs)-1])
	if m == nil {
		return nil
	}
	app := lastIndexOf(segs[:len(segs)-1], "app")
	if app < 0 {
		return nil
	}
	dirs := append([]string{}, segs[app+1:len(segs)-1]...)
	if m[1] != "index" {
		dirs = append(dirs, m[1])
	}
	urlPath := nextURL(dirs)
	var out []Route
	for i, l := range lines {
		t := strings.TrimSpace(l)
		var verb string
		if vm := nextVerbFunc.FindStringSubmatch(t); vm != nil {
			verb = vm[1]
		} else if vm := nextVerbConst.FindStringSubmatch(t); vm != nil {
			verb = vm[1]
		}
		if !httpMethods[verb] {
			continue
		}
		out = append(out, Route{
			Method: verb, Path: urlPath, Handler: verb, Framework: FrameworkExpo,
			Line: i + 1, Confidence: model.ConfidenceHigh,
		})
	}
	return out
}
