package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ---------------------------------------------------------------- Express
//
// An Express route and an HTTP client request are spelled alike:
// `router.get('/x', handler)` serves a route, `api.get('/x')` sends one. The
// reader used to accept any `ident.verb('/path', ...)` that was not on a short
// list of client names, so an axios instance named `api`, a SvelteKit fetch
// wrapper imported as `api`, `cookies.delete('jwt', ...)` and a
// RESTDataSource's `this.get('launches', ...)` were all reported as endpoints
// the application serves, and the client calls then bound to them.
//
// So the receiver is classified before a call is read as a route:
//
//   - by its initialiser in the file: `express()`, `Router()`,
//     `new Router()`, `require('express')`, `new Koa()`, `fastify()`,
//     `new Hono()` make a server; `axios.create()`, `ky.create()`,
//     `create()` from apisauce, `new SomethingClient()` make a client;
//   - by its import: a binding imported from an HTTP client package is a
//     client;
//   - when neither says, by the call's shape: a route registration is a
//     statement of its own whose last argument is a handler (a function, a
//     name, a wrapper call). A call that is awaited, returned, assigned,
//     passed as an argument or followed by `.then(`, or whose last argument
//     is data (an object, a string, a number), is a request.
//
// An unknown receiver whose call does not have the shape of a route emits
// nothing: a missing route is a miss, a false one misleads every binding made
// to it.

// recvKind is what a receiver was found to be.
type recvKind int

const (
	recvUnknown recvKind = iota
	recvServer
	recvClient
)

var (
	// `const|let|var NAME = INIT`, `NAME = INIT` (a class field or a
	// reassignment) and `this.NAME = INIT`.
	jsBinding = relazy.New(`(?m)(?:\b(?:const|let|var)\s+|\bthis\s*\.\s*|^\s*(?:(?:private|public|protected|readonly|static)\s+)*)([A-Za-z_$][\w$]*)\s*(?::\s*[\w$.<>\[\], ]+)?=\s*(?:await\s+)?([^=>;\n][^;\n]*)`)
	// An initialiser that makes a server app or router.
	jsServerInit = relazy.New(`^(?:new\s+)?(?:express(?:\s*\.\s*Router)?|Router|KoaRouter|Koa|fastify|Fastify|Hono|OpenAPIHono|polka|connect|restify\s*\.\s*createServer|createRouter)\s*(?:<[^>]*>)?\s*\(|^require\s*\(\s*['"](?:express|@koa/router|koa-router|koa|fastify|polka|restify)['"]\s*\)`)
	// An initialiser that makes an HTTP client.
	jsClientInit = relazy.New(`^(?:(?:axios|Axios|ky|got|superagent|ofetch|redaxios|apisauce)\s*\.\s*(?:create|extend|agent)\s*\(|(?:wretch|ky|ofetch|\$fetch|create|createClient|createApi|createFetch|setupCache)\s*(?:<[^>]*>)?\s*\(|new\s+[\w$.]*(?:Client|Api|API|Http|HttpClient|Apisauce|Service|DataSource|Axios)\s*(?:<[^>]*>)?\s*\()`)
	// HTTP client packages: a binding imported from one is a client.
	// `import * as api from './api'`: a module of functions, never a router
	// object.
	jsNamespaceImport = relazy.New(`(?m)^\s*import\s+\*\s+as\s+([A-Za-z_$][\w$]*)\s+from\b`)
	jsClientModule    = relazy.New(`^(?:axios|redaxios|ky|ky-universal|got|superagent|node-fetch|cross-fetch|isomorphic-fetch|apisauce|wretch|ofetch|undici|needle|@angular/common/http|@apollo/datasource-rest|apollo-datasource-rest|supertest)(?:/.*)?$`)
)

// expressReceiverKinds reads the receivers a file declares or imports and
// classifies each.
func expressReceiverKinds(src string) map[string]recvKind {
	kinds := map[string]recvKind{}
	set := func(name string, k recvKind) {
		// A server initialiser anywhere wins over a client one: a file that
		// both creates a router and a client for it is a server file.
		if kinds[name] == recvServer {
			return
		}
		kinds[name] = k
	}
	for _, m := range jsBinding.FindAllStringSubmatch(src, -1) {
		init := strings.TrimSpace(m[2])
		switch {
		case jsServerInit.MatchString(init):
			set(m[1], recvServer)
		case jsClientInit.MatchString(init):
			set(m[1], recvClient)
		}
	}
	r := JSRouters{Imports: map[string]JSImport{}}
	for _, line := range strings.Split(src, "\n") {
		r.readImport(strings.TrimSpace(line))
	}
	for _, m := range jsNamespaceImport.FindAllStringSubmatch(src, -1) {
		set(m[1], recvClient)
	}
	for name, imp := range r.Imports {
		if jsClientModule.MatchString(imp.Module) {
			set(name, recvClient)
		}
	}
	return kinds
}

// expressVerbs are the method names read as routes; `del` is Koa's and
// Express 3's spelling of DELETE.
var expressVerbs = map[string]string{
	"get": "GET", "post": "POST", "put": "PUT", "patch": "PATCH", "delete": "DELETE",
	"del": "DELETE", "all": "",
}

// expressRouteCall is one route registration read from a call.
type expressRouteCall struct {
	Receiver string
	Line     int
	At       int // the offset of the call's name
	Route    Route
}

// expressRouteCalls reads the route registrations of a JS/TS file.
func expressRouteCalls(src string) []expressRouteCall {
	v := newCodeView(src, scanJS)
	calls := v.allCalls()
	if len(calls) == 0 {
		return nil
	}
	kinds := expressReceiverKinds(src)
	var consts *constSet
	pathsOf := func(a scanArg, kind recvKind) (paths []readPath, literal bool) {
		path, ok := expressPathArg(v, a)
		if ok && !strings.Contains(path, "${") {
			return []readPath{{val: path, full: true}}, true
		}
		if consts == nil {
			consts = readConsts(v)
		}
		return expressNamedPaths(v.arg(a), path, kind, consts), ok
	}
	hono := honoImport.MatchString(src)
	// left is the paths a call leaves to the verbs chained on it: those of
	// `app.route('/x').get(h).post(h)`, whose verbs take handlers only, and in
	// Hono those of the verb before, `app.get('/x', h).post(h)`.
	type chained struct {
		paths    []readPath
		literal  bool
		handlers bool // every argument after it is a handler
	}
	left := map[int]chained{}
	var out []expressRouteCall
	for i, c := range calls {
		if c.Name == "route" && len(c.Args) == 1 && c.RecvStart < c.NameStart && !hono {
			if receiver, kind := expressReceiverOf(v, i, kinds); receiver != "" && kind != recvClient {
				if paths, literal := pathsOf(c.Args[0], kind); len(paths) > 0 && !isURL(paths[0].val) {
					left[i] = chained{paths, literal, true}
				}
			}
			continue
		}
		verb, isVerb := expressVerbs[c.Name]
		if !isVerb || c.RecvStart >= c.NameStart || len(c.Args) == 0 {
			continue
		}
		from, inherits := left[c.Prev]
		inherits = inherits && (from.handlers || len(c.Args) == 1 || v.funcLiteral(c.Args[0]))
		if len(c.Args) < 2 && !inherits {
			continue
		}
		receiver, kind := expressReceiverOf(v, i, kinds)
		if kind == recvClient || receiver == "" {
			continue
		}
		paths, literalPath := from.paths, from.literal
		first := 0 // the first argument that is no path
		if !inherits {
			paths, literalPath = pathsOf(c.Args[0], kind)
			first = 1
		}
		if len(paths) == 0 || isURL(paths[0].val) {
			continue // a URL is something this code requests, never a route it serves
		}
		if inherits || hono {
			left[i] = chained{paths, literalPath, from.handlers}
		}
		if !inherits && !strings.HasPrefix(paths[0].val, "/") && len(c.Args) > 2 {
			// koa-router's named route: router.get('user', '/users/:id', h).
			if p, ok := v.literal(c.Args[1]); ok && strings.HasPrefix(p, "/") {
				paths = []readPath{{val: p, full: true}}
			}
		}
		last := c.Args[len(c.Args)-1]
		if !expressHandlerShaped(v, last) {
			continue // the last argument is data: a request body or options
		}
		if kind == recvUnknown && !literalPath && !expressRouterName.MatchString(lastIdent(receiver)) {
			continue
		}
		if kind == recvUnknown && !inherits && !expressUnknownIsRoute(v, i, paths[0].val) ||
			kind == recvUnknown && inherits && !expressStatement(v, i) {
			continue
		}
		r := Route{Method: verb, Framework: FrameworkExpress, Line: v.line(c.NameStart),
			Confidence: model.ConfidenceHigh}
		var in inlineAt
		r.Handler, in = expressHandler(v, last, 2)
		r.setInline(in)
		for _, a := range c.Args[min(first, len(c.Args)-1) : len(c.Args)-1] {
			if t := strings.TrimSpace(v.arg(a)); jsIdentPath.MatchString(t) {
				r.Middlewares = append(r.Middlewares, lastIdent(t))
			}
		}
		for _, p := range paths {
			r.Path, r.Unresolved = p.val, unreadNote(readPath{full: true}, p, readPath{full: true})
			out = append(out, expressRouteCall{Receiver: receiver, Line: r.Line, At: c.NameStart, Route: r})
		}
	}
	return out
}

// expressReceiverOf names the router a verb call is made on and classifies
// it. A chain (`Router().get(...).post(...)`, `router.route('/x').get(h)`)
// is classified by its first call.
func expressReceiverOf(v *codeView, i int, kinds map[string]recvKind) (string, recvKind) {
	c := v.calls[i]
	if c.Prev >= 0 {
		ch := v.chain(i)
		first := v.calls[ch[0]]
		root := strings.TrimPrefix(v.recv(first), "this.")
		for _, j := range ch[:len(ch)-1] {
			name := v.calls[j].Name
			if _, verb := expressVerbs[name]; !verb && !expressChained[name] && j != ch[0] {
				return "", recvClient // `.then(...)`, `.json()`: not a router chain
			}
		}
		if root != "" {
			if expressNoiseReceivers[root] || expressClientReceivers[root] {
				return "", recvClient
			}
			return root, kinds[root]
		}
		// The chain starts with a call: `Router().get(...)`,
		// `express.Router().get(...)`.
		head := strings.TrimSpace(v.text(first.RecvStart, first.Open))
		if jsServerInit.MatchString(head + "(") {
			// Named by the variable the chain is assigned to, which is what
			// a mount of it names.
			if name := jsMadeRouter(v, first); name != "" {
				return name, recvServer
			}
			return first.Name, recvServer
		}
		return "", recvClient
	}
	recv := v.recv(c)
	recv = strings.TrimPrefix(recv, "this.")
	if recv == "" || recv == "this" || !jsIdentPath.MatchString(recv) {
		return "", recvClient
	}
	name := lastIdent(recv)
	root := recv
	if k := strings.Index(recv, "."); k >= 0 {
		root = recv[:k]
	}
	if expressNoiseReceivers[root] || expressClientReceivers[root] ||
		expressNoiseReceivers[name] || expressClientReceivers[name] || expressNeverRouter[name] {
		return "", recvClient
	}
	return name, kinds[name]
}

// expressChained are the methods beside the verbs that a router chain may go
// through.
var expressChained = map[string]bool{
	"use": true, "route": true, "basePath": true, "on": true, "openapi": true, "param": true, "prefix": true,
}

// expressNeverRouter are receivers that have get/delete methods and are never
// a router: the request's cookies, headers and query, collections.
var expressNeverRouter = map[string]bool{
	"cookies": true, "cookie": true, "headers": true, "searchParams": true, "params": true,
	"query": true, "map": true, "cache": true, "store": true, "storage": true,
	"localStorage": true, "sessionStorage": true, "formData": true, "session": true,
	"queryClient": true, "redis": true, "client": true, "db": true, "knex": true,
	"apisauce": true,
}

// expressPathArg is the route path of the first argument: a literal, or the
// raw text of a template literal (a substitution kept as written).
func expressPathArg(v *codeView, a scanArg) (string, bool) {
	if p, ok := v.literal(a); ok {
		return p, true
	}
	s := strings.TrimSpace(v.arg(a))
	if len(s) >= 2 && s[0] == '`' && s[len(s)-1] == '`' {
		return s[1 : len(s)-1], true
	}
	return "", false
}

// expressRouterName is a receiver of unknown origin that a path held in a name
// is taken for a route on. `config.get(KEY, fallback)` has the shape of a
// route and a value may well start with "/", so the shape is not enough.
var expressRouterName = relazy.New(`(?i)^(?:api|server|fastify|instance|r)$|(?:app|router|routes)$`)

// expressNamedPaths reads a path that is no plain literal: a constant, a
// template, a list of either. written is a template's own text, kept as the
// path when its substitutions are not known: `/users/${id}` shows the part it
// lacks. A name whose value the file does not give is a route only on a
// receiver known to be a router (`config.get(KEY, fallback)` is not one).
func expressNamedPaths(expr, written string, kind recvKind, consts *constSet) []readPath {
	var out []readPath
	for _, p := range consts.pathList(expr) {
		switch {
		case p.full && (strings.HasPrefix(p.val, "/") || strings.HasPrefix(p.val, "*")):
		case p.full:
			continue
		case written != "":
			p.val = written
		case kind != recvServer || strings.HasPrefix(strings.TrimSpace(expr), "/"):
			continue // not a router, or a regular expression
		default:
			p.val = ensureLeadingSlash(p.val)
		}
		out = append(out, p)
	}
	return out
}

// expressHandlerShaped reports whether a route call's last argument can be a
// handler: a function literal, a name (`ctrl.list`), or a call that returns
// one (`asyncHandler(fn)`, `ctrl.list.bind(ctrl)`). An object, array,
// string, number or keyword literal is data.
func expressHandlerShaped(v *codeView, a scanArg) bool {
	if v.funcLiteral(a) {
		return true
	}
	t := strings.TrimSpace(v.code[a.Start:a.End])
	switch t {
	case "null", "undefined", "true", "false", "this":
		return false
	}
	if jsIdentPath.MatchString(t) {
		return true
	}
	if t == "" || !isIdentByte(t[0]) || (t[0] >= '0' && t[0] <= '9') {
		return false
	}
	// A call: the text ends with the call's closing parenthesis.
	return strings.HasSuffix(t, ")") && strings.Contains(t, "(")
}

// expressHandler names the handler of the last argument, or gives the line
// span of a function literal. A wrapper call (`asyncHandler(fn)`,
// `catchErrors(async (req, res) => {...})`) is looked through to its last
// argument, depth levels deep.
func expressHandler(v *codeView, a scanArg, depth int) (string, inlineAt) {
	if v.funcLiteral(a) {
		return "", v.inlineSpanAt(a)
	}
	t := strings.TrimSpace(v.arg(a))
	if jsIdentPath.MatchString(t) {
		return lastIdent(t), inlineAt{}
	}
	if depth == 0 {
		return "", inlineAt{}
	}
	// `x.bind(...)` names x.
	open := strings.Index(t, "(")
	if open > 0 && strings.HasSuffix(strings.TrimSpace(t[:open]), ".bind") {
		callee := strings.TrimSuffix(strings.TrimSpace(t[:open]), ".bind")
		if jsIdentPath.MatchString(callee) {
			return lastIdent(callee), inlineAt{}
		}
	}
	// The wrapper's own call: the one whose parentheses close the argument.
	for _, c := range v.calls {
		if c.Close == a.End-1 && c.RecvStart >= a.Start && len(c.Args) > 0 {
			return expressHandler(v, c.Args[len(c.Args)-1], depth-1)
		}
	}
	return "", inlineAt{}
}

// expressUnknownIsRoute decides a call on a receiver of unknown origin by its
// shape: a statement of its own, a path a router accepts (`/x` or `*`; a
// koa-router named route's path is its second argument), and no data
// (`null`, an object, a number) among the arguments between path and handler.
func expressUnknownIsRoute(v *codeView, i int, path string) bool {
	c := v.calls[i]
	if !strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "*") {
		p2, ok := v.literal(c.Args[1])
		if !ok || !strings.HasPrefix(p2, "/") || len(c.Args) < 3 {
			return false
		}
	}
	for _, a := range c.Args[1 : len(c.Args)-1] {
		t := strings.TrimSpace(v.code[a.Start:a.End])
		if t == "" {
			return false
		}
		switch {
		case t == "null" || t == "undefined" || t == "true" || t == "false":
			return false
		case t[0] == '{' || (t[0] >= '0' && t[0] <= '9'):
			return false
		}
	}
	return expressStatement(v, i)
}

// expressStatement reports whether a call chain is a statement of its own,
// the way a route registration is written: not awaited, returned, assigned,
// passed as an argument, or continued with `.then(`.
func expressStatement(v *codeView, i int) bool {
	ch := v.chain(i)
	first := v.calls[ch[0]]
	code := v.code
	j := first.RecvStart - 1
	for j >= 0 && (code[j] == ' ' || code[j] == '\t' || code[j] == '\n' || code[j] == '\r') {
		j--
	}
	if j >= 0 {
		switch code[j] {
		case '=', '(', ',', ':', '?', '[', '!', '&', '|', '+', '-', '<', '>':
			return false
		}
		if isIdentByte(code[j]) {
			k := j
			for k >= 0 && isIdentByte(code[k]) {
				k--
			}
			switch code[k+1 : j+1] {
			case "return", "await", "yield", "void", "typeof", "throw", "new", "export", "default", "in", "of", "case":
				return false
			}
		}
	}
	// Continued after the call: `.then(`, `.catch(`, `.json()`. A further
	// route verb on the same chain is a router chain and stays a statement.
	end := v.calls[i].Close + 1
	for end < len(code) && (code[end] == ' ' || code[end] == '\t' || code[end] == '\n' || code[end] == '\r') {
		end++
	}
	if end < len(code) && code[end] == '.' {
		for _, c := range v.calls {
			if c.Prev == i {
				if _, verb := expressVerbs[c.Name]; verb || expressChained[c.Name] {
					return true
				}
				return false
			}
		}
		return false
	}
	return true
}

// expressCallReceivers maps each route call's line to the router it is called
// on, for ExpressRouters.
func expressCallReceivers(src string) map[int]string {
	out := map[int]string{}
	for _, rc := range expressRouteCalls(src) {
		if _, seen := out[rc.Line]; !seen {
			out[rc.Line] = rc.Receiver
		}
	}
	return out
}

func extractExpress(lines []string) []Route { return expressRoutes(lines, nil) }

// expressRoutes is extractExpress for the calls whose own path keep accepts.
func expressRoutes(lines []string, keep func(path string) bool) []Route {
	var out []Route
	// Mounts within the file, with any middleware between the path and the
	// router: app.use('/api', auth, api).
	src := strings.Join(lines, "\n")
	routers := ExpressRouters([]byte(src))
	var appMiddlewares []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") {
			continue
		}
		if um := expressUse.FindStringSubmatch(trimmed); um != nil {
			mw := um[2]
			if mw != "" && !expressNoiseReceivers[mw] && expressIdent.MatchString(mw) {
				appMiddlewares = append(appMiddlewares, lastIdent(mw))
			}
		}
	}
	// @fastify/autoload serves a plugin that exports autoPrefix below it.
	auto := ""
	if m := fastifyAutoPrefix.FindStringSubmatch(src); m != nil {
		auto = m[1]
	}
	for _, rc := range expressRouteCalls(src) {
		r := rc.Route
		if keep != nil && !keep(r.Path) {
			continue
		}
		pfx := routers.Prefixes[rc.Receiver]
		if routers.plugins != nil {
			pfx = joinRoutePath(routers.plugins.prefix(rc.At), pfx)
		}
		if auto != "" {
			pfx = joinRoutePath(auto, pfx)
		}
		if pfx != "" {
			r.Path = joinRoutePath(pfx, r.Path)
		}
		// Middleware the file applies with app.use() runs before its routes.
		r.Middlewares = append(append([]string{}, appMiddlewares...), r.Middlewares...)
		out = append(out, r)
	}
	return out
}
