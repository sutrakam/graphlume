package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// chi's `r.With(mw...).Get("/x", h)` registers a route on r with extra
// middleware for that route alone. The route readers match `r.Get(` with an
// identifier before the dot, so the call chained on With was not a route.
var goWithCall = relazy.New(`\b(\w+)\s*\.\s*With\s*\(`)

// goStripWith rewrites `r.With(a, b).Get(` to `r.Get(` on one line and
// returns the middleware With named.
func goStripWith(line string) (string, []string) {
	if !strings.Contains(line, ".With(") && !strings.Contains(line, ".With (") {
		return line, nil
	}
	var mws []string
	for {
		loc := goWithCall.FindStringSubmatchIndex(line)
		if loc == nil {
			return line, mws
		}
		open := loc[1] - 1
		depth, end := 0, -1
		for k := open; k < len(line); k++ {
			switch line[k] {
			case '(':
				depth++
			case ')':
				depth--
			}
			if depth == 0 {
				end = k
				break
			}
		}
		if end < 0 {
			return line, mws
		}
		rest := strings.TrimLeft(line[end+1:], " \t")
		if !strings.HasPrefix(rest, ".") {
			return line, mws // r.With(mw) assigned or passed on: not a route here
		}
		for _, a := range splitTopLevelArgs(line[open+1:] + ")") {
			if id := lastIdent(strings.TrimSpace(a)); id != "" && jsIdentPath.MatchString(strings.TrimSpace(a)) {
				mws = append(mws, id)
			}
		}
		line = line[:loc[3]] + rest
	}
}

// goInlineHandlers gives a Go route whose handler is a function literal
// (`r.Get("/ping", func(w http.ResponseWriter, r *http.Request) {...})`) the
// literal's line span instead of the name `func`.
func goInlineHandlers(lines []string, routes []Route) []Route {
	need := false
	for _, r := range routes {
		if r.Handler == "func" {
			need = true
			break
		}
	}
	if !need {
		return routes
	}
	v := newCodeView(strings.Join(lines, "\n"), scanGo)
	type written struct {
		path string
		span inlineAt
	}
	spans := map[int][]written{} // by line
	for _, c := range v.allCalls() {
		if len(c.Args) < 2 || c.RecvStart >= c.NameStart {
			continue
		}
		last := c.Args[len(c.Args)-1]
		if !v.funcLiteral(last) {
			continue
		}
		p, ok := v.literal(c.Args[0])
		if !ok {
			continue
		}
		line := v.line(c.NameStart)
		spans[line] = append(spans[line], written{p, v.inlineSpanAt(last)})
	}
	for k := range routes {
		if routes[k].Handler != "func" {
			continue
		}
		routes[k].Handler = ""
		for _, w := range spans[routes[k].Line] {
			if sameRouteTail(routes[k].Path, w.path) {
				routes[k].setInline(w.span)
			}
		}
	}
	return routes
}

// sameRouteTail reports whether a route's path, its group's prefix joined on,
// ends with the path the route call wrote, or the other way round. A trailing
// slash is not part of the comparison: gin's `g.GET("/", h)` on a group made
// for "/api/ping" is the route /api/ping, which does not end in "/", and its
// func literal handler went unmatched.
func sameRouteTail(route, written string) bool {
	r, w := strings.TrimSuffix(route, "/"), strings.TrimSuffix(written, "/")
	return w == "" || strings.HasSuffix(r, w) || strings.HasSuffix(w, r)
}

// goReceivers is the router each registration's receiver stands for, by line
// and name: chi's Route closures reuse one name for several routers.
type goReceivers map[int]map[string]GoRouterVar

// note is the walkGoRouterScopes hook that fills it.
func (g goReceivers) note(lines []string) func(int, string, func(string) (GoRouterVar, bool)) {
	return func(i int, _ string, resolve func(string) (GoRouterVar, bool)) {
		line, _ := goStripWith(strings.TrimSpace(lines[i]))
		for _, m := range goRegister.FindAllStringSubmatch(line, -1) {
			g.keep(i+1, m[1], resolve)
		}
		// `r.Group("/x").GET(...)`, and a chain that goes on below.
		for _, m := range goChainStart.FindAllStringSubmatch(line, -1) {
			g.keep(i+1, m[1], resolve)
		}
	}
}

func (g goReceivers) keep(line int, name string, resolve func(string) (GoRouterVar, bool)) {
	if v, ok := resolve(name); ok {
		if g[line] == nil {
			g[line] = map[string]GoRouterVar{}
		}
		g[line][name] = v
	}
}

// goChained are the methods a chain of registrations may go through: gin's
// return the router, and any other returns something else.
var goChained = map[string]bool{
	"Group": true, "Use": true, "With": true, "PathPrefix": true, "Handle": true, "HandleFunc": true, "Any": true, "Match": true,
	"Get": true, "Post": true, "Put": true, "Patch": true, "Delete": true,
	"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true,
	"Subrouter": true, "NewRoute": true, "Host": true, "Schemes": true, "Name": true, "Path": true, "Methods": true, "Headers": true, "Queries": true, "MatcherFunc": true,
}

var (
	goChainStart  = relazy.New(`(?:^|[^\w.])(\w+)\s*\.\s*(?:Group|Use|With)\s*\(`)
	goHostPattern = relazy.New(`^[\w-]+(?:\.[\w-]+)*(?::\d+)?(/.*)$`)
	goHandlerArg  = relazy.New(`^&?([\w.]+(?:\{\}\.\w+)?)`)
	goVerbConst   = relazy.New(`^http\.Method(Get|Head|Post|Put|Patch|Delete|Connect|Options|Trace)$`)
	goVerbLiteral = relazy.New(`^(?:GET|HEAD|POST|PUT|PATCH|DELETE|CONNECT|OPTIONS|TRACE)$`)
	goCallForms   = relazy.New(`\.\s*(?:Handle|HandleFunc)\s*\(`)
	goStripPrefix = relazy.New(`\bhttp\.StripPrefix\s*\(\s*("[^"]*")\s*,\s*(\w+)\s*\)`)
)

// goVerb reads a method argument: "PATCH", http.MethodPatch, or a constant
// that is one of those.
func goVerb(expr string, consts *constSet) (string, bool) {
	expr = strings.TrimSpace(expr)
	if m := goVerbConst.FindStringSubmatch(expr); m != nil {
		return strings.ToUpper(m[1]), true
	}
	if raw, ok := consts.exprs[expr]; ok && !consts.bad[expr] {
		expr = raw
		if m := goVerbConst.FindStringSubmatch(expr); m != nil {
			return strings.ToUpper(m[1]), true
		}
	}
	if s, ok := stringLiteral(expr, scanGo); ok && goVerbLiteral.MatchString(strings.ToUpper(s)) {
		return strings.ToUpper(s), true
	}
	return "", false
}

// goVerbs reads several method arguments, leaving out the verbs this package
// does not report. read is false when one of them is not known: the route then
// answers methods that cannot be listed.
func goVerbs(exprs []string, consts *constSet) (verbs []string, read bool) {
	for _, e := range exprs {
		m, ok := goVerb(e, consts)
		if !ok {
			return []string{""}, false
		}
		if httpMethods[m] {
			verbs = append(verbs, m)
		}
	}
	return verbs, true
}

// maxWiths is how many With() calls of one chain a route's middleware is read
// from.
const maxWiths = 32

// goCallRoutes reads the registrations goRouterVerb does not: net/http's and
// gorilla's Handle and HandleFunc, the forms that take the method as an
// argument (gin's Handle, chi's Method, echo's and fiber's Add, Match), those
// that answer every method (Any, All), and a verb call whose path is not a
// literal or is written on the next line.
//
// Handle is two calls. net/http's and gorilla's is Handle(path, handler);
// gin's is Handle(method, path, handlers...), and reading its method as a path
// reported the route "ANY PATCH". A method in the first place tells them apart.
// The names shared with other libraries (Any, Add, a verb with a value) are
// read only on a receiver proven to be a router.
func goCallRoutes(lines []string, routers goReceivers, registered map[int]bool, owners []string) []Route {
	src := strings.Join(lines, "\n")
	if len(routers) == 0 && !goCallForms.MatchString(src) {
		return nil
	}
	v := newCodeView(src, scanGo)
	calls := v.allCalls()
	next := map[int]int{}
	for i, c := range calls {
		if c.Prev >= 0 {
			next[c.Prev] = i
		}
	}
	// What each chain says before and after a call, carried along the chain:
	// a chain may be as long as the file.
	consts := readConsts(v)
	first := v.firsts()
	methods := make([]int, len(calls)) // the last Methods() after each call, or -1
	for i := len(calls) - 1; i >= 0; i-- {
		methods[i] = -1
		if j, ok := next[i]; ok {
			if methods[i] = methods[j]; methods[i] < 0 && calls[j].Name == "Methods" && len(calls[j].Args) > 0 {
				methods[i] = j
			}
		}
	}
	under := make([]string, len(calls)) // the PathPrefix and Group before each call
	withs := make([]int, len(calls))    // the nearest With before it, or -1
	strays := make([]bool, len(calls))  // a call before it returns no router
	onlyWith := make([]bool, len(calls))
	for i, c := range calls {
		withs[i], onlyWith[i] = -1, true
		if c.Prev < 0 || c.Prev >= i {
			continue
		}
		before := calls[c.Prev]
		strays[i] = strays[c.Prev] || !goChained[before.Name]
		onlyWith[i] = onlyWith[c.Prev] && before.Name == "With"
		under[i], withs[i] = under[c.Prev], withs[c.Prev]
		switch {
		case len(before.Args) == 0:
		case before.Name == "With":
			withs[i] = c.Prev
		case before.Name == "PathPrefix" || before.Name == "Group":
			under[i] = joinRoutePath(under[i], consts.path(v.arg(before.Args[0])).val)
		}
	}
	type muxKey struct{ fn, name string }
	stripped := map[muxKey]string{}
	for i, l := range lines {
		if m := goStripPrefix.FindStringSubmatch(l); m != nil && !strings.HasPrefix(strings.TrimSpace(l), "//") {
			p, _ := stringLiteral(m[1], scanGo)
			k := muxKey{owners[i], m[2]}
			if old, seen := stripped[k]; seen && old != p {
				p = UnreadPart
			}
			stripped[k] = p
		}
	}

	var tab *goTables
	tables := func() *goTables {
		if tab == nil {
			tab = readGoTables(v)
		}
		return tab
	}

	out := goGatewayRoutes(v)
	for i, c := range calls {
		if c.RecvStart >= c.NameStart || len(c.Args) < 2 {
			continue
		}
		args := make([]string, len(c.Args))
		for k, a := range c.Args {
			args[k] = strings.TrimSpace(v.arg(a))
		}
		line := v.line(c.NameStart)
		root := lastIdent(v.recv(calls[first[i]]))
		router, isRouter := routers[line][root]
		if !isRouter && first[i] != i {
			router, isRouter = routers[v.line(calls[first[i]].NameStart)][root]
		}
		verbs, readMethod := []string{""}, true
		pathAt, handlerAt := 0, 1
		framework := FrameworkGoChi
		switch c.Name {
		case "Handle", "HandleFunc":
			framework = FrameworkGoHTTP
			_, isVerb := goVerb(args[0], consts)
			if !isVerb && (!isRouter || len(args) <= 2) {
				if len(args) > 2 {
					continue // no router's Handle takes three arguments that are not a method first
				}
				break
			}
			if len(args) < 3 {
				break
			}
			framework, pathAt, handlerAt = FrameworkGoChi, 1, len(args)-1
			verbs, readMethod = goVerbs(args[:1], consts)
		case "Add", "Method", "MethodFunc":
			if !isRouter || len(args) < 3 {
				continue
			}
			pathAt, handlerAt = 1, len(args)-1
			verbs, readMethod = goVerbs(args[:1], consts)
		case "Match":
			if !isRouter || len(args) < 3 {
				continue
			}
			pathAt, handlerAt = 1, len(args)-1
			verbs, readMethod = []string{""}, false
			if _, list, ok := strings.Cut(args[0], "{"); ok && strings.HasPrefix(args[0], "[]string") {
				verbs, readMethod = goVerbs(splitTopLevelArgs(list), consts)
			}
		case "Any", "All":
			if !isRouter {
				continue
			}
		default:
			verb := strings.ToUpper(c.Name)
			if !isRouter || !httpMethods[verb] || registered[line] && onlyWith[i] || strays[i] {
				continue
			}
			verbs = []string{verb}
		}

		if rows := tables().rowsFor(c, args); rows != nil {
			for _, row := range rows {
				out = append(out, goTableRoute(row, args, pathAt, handlerAt, c.Name, framework, consts, router, isRouter, Route{
					Line: line, Router: owners[line-1], Confidence: model.ConfidenceHigh})...)
			}
			continue
		}
		path := consts.path(args[pathAt])
		literal := path.full && strings.HasPrefix(args[pathAt], `"`)
		if isURL(path.val) || !literal && !isRouter && root != "http" && !(root == "mux" && framework == FrameworkGoHTTP) && (!path.full || !strings.HasPrefix(path.val, "/")) {
			// A value on a receiver nothing proves to be a router: a map, a
			// cache, a client.
			continue
		}
		if framework == FrameworkGoHTTP {
			if pm := goPatternMethod.FindStringSubmatch(path.val); pm != nil {
				// A verb this package does not report means the registration
				// is not one of the endpoints it claims to cover, so it is
				// skipped, not widened.
				if !httpMethods[pm[1]] {
					continue
				}
				verbs, path.val = []string{pm[1]}, pm[2]
			}
			path.val = goPatternPath(path.val)
		}
		// gorilla/mux chains .Methods("POST") onto the registration. A
		// restriction to verbs this package does not report leaves no route it
		// covers, rather than one answering every method.
		prefix := ""
		if isRouter {
			prefix = router.Prefix
		}
		if p, ok := stripped[muxKey{owners[line-1], root}]; ok && prefix == "" {
			prefix = p
		}
		var mws []string
		for j, n := withs[i], 0; j >= 0 && n < maxWiths; j, n = withs[j], n+1 {
			var names []string
			for _, a := range calls[j].Args {
				if t := strings.TrimSpace(v.arg(a)); jsIdentPath.MatchString(t) {
					names = append(names, lastIdent(t))
				}
			}
			mws = append(names, mws...)
		}
		if under[i] != "" {
			prefix = joinRoutePath(prefix, under[i])
		}
		if j := methods[i]; j >= 0 {
			exprs := make([]string, len(calls[j].Args))
			for k, a := range calls[j].Args {
				exprs[k] = v.arg(a)
			}
			verbs, readMethod = goVerbs(exprs, consts)
		}

		full := path.val
		if prefix != "" {
			full = joinRoutePath(prefix, full)
		} else if !path.full {
			full = ensureLeadingSlash(full)
		} else if full == "" && isRouter {
			full = "/"
		}
		r := Route{Path: full, Framework: framework, Line: line, Middlewares: mws,
			Confidence: model.ConfidenceHigh, Router: owners[line-1],
			Unresolved: unreadNote(readPath{full: !strings.Contains(prefix, UnreadPart)}, path, readPath{full: readMethod})}
		if handler := c.Args[handlerAt]; v.funcLiteral(handler) {
			r.setInline(v.inlineSpanAt(handler))
		} else if m := goHandlerArg.FindStringSubmatch(args[handlerAt]); m != nil {
			r.Handler = lastIdent(m[1])
			r.HandlerRecv, r.HandlerSelector = goHandlerReceiver(lines, line-1, m[1])
		}
		for _, verb := range verbs {
			rv := r
			rv.Method = verb
			out = append(out, rv)
		}
	}
	return out
}
