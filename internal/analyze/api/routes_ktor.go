package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

var (
	// A Kotlin file is read as Ktor only when it imports Ktor: a `get("/x")`
	// call is otherwise any function of that name.
	ktorImport = relazy.New(`(?m)^\s*import\s+io\.ktor\.`)
	// `fun Route.users() {` and `fun Route.users() = route("/x") { ... }` hold
	// routes of the router they are called on.
	ktorExtFun = relazy.New(`\bfun\s+(?:Route|Routing)\.(\w+)\s*\(`)
)

// ktorFun is one Route extension function and where its body is.
type ktorFun struct {
	name       string
	start, end int
}

func ktorFuns(v *codeView) []ktorFun {
	var out []ktorFun
	v.build()
	for _, m := range ktorExtFun.FindAllStringSubmatchIndex(v.code, -1) {
		params, ok := v.pair[m[1]-1]
		if !ok {
			continue
		}
		open := bodyOpen(v.code, params, "{")
		if open < 0 {
			continue
		}
		if end, ok := v.pair[open]; ok {
			out = append(out, ktorFun{v.code[m[2]:m[3]], params, end})
		}
	}
	return out
}

// ktorScope is what holds a call: the prefix of the route("/p") { } blocks
// around it, the Route extension function it is in, and whether it is in a
// routing scope at all. A verb outside one is an ordinary function call.
type ktorScope struct {
	prefix, fun string
	routing     bool
	// method is that of the route("/p", HttpMethod.Get) or method() block
	// around it: "" for none, "?" for one that is not read.
	method string
}

// ktorScopes reads that of every call, each from the call it is written in,
// which always comes before it.
func ktorScopes(v *codeView, funs []ktorFun, consts *constSet) []ktorScope {
	calls := v.allCalls()
	spans := make([]scanArg, len(funs))
	for i, f := range funs {
		spans[i] = scanArg{f.start, f.end}
	}
	bodies := newNestedSpans(spans) // funs are in source order, so indexes agree
	out := make([]ktorScope, len(calls))
	for i, c := range calls {
		var s ktorScope
		if c.Parent >= 0 && c.Parent < i {
			p := calls[c.Parent]
			s = out[c.Parent]
			switch {
			case p.BlockOpen < 0 || c.NameStart < p.BlockOpen:
				// held by the parentheses, not the block
			case p.Name == "routing":
				s.routing = true
			case p.Name == "route" && p.RecvStart == p.NameStart && len(p.Args) > 0:
				s.prefix = joinRoutePath(joinRoutePath(s.prefix, consts.path(v.arg(p.Args[0])).val), "")
				if len(p.Args) > 1 {
					s.method = ktorMethodOf(v.arg(p.Args[1]))
				}
			case p.Name == "method" && p.RecvStart == p.NameStart && len(p.Args) == 1:
				s.method = ktorMethodOf(v.arg(p.Args[0]))
			}
		}
		if f := bodies.at(c.NameStart); f >= 0 && (s.fun != funs[f].name || !s.routing) {
			s.fun, s.routing = funs[f].name, true
		}
		out[i] = s
	}
	return out
}

// extractKtor reads `routing { get("/x") { } }` trees, composing the path of
// each nested `route("/p") { }`. A verb call outside a routing scope is an
// ordinary function call and yields nothing.
func extractKtor(lines []string) []Route {
	src := strings.Join(lines, "\n")
	if !ktorImport.MatchString(src) {
		return nil
	}
	v := newCodeView(src, scanKotlin)
	calls := v.allCalls()
	consts := readConsts(v)
	scopes := ktorScopes(v, ktorFuns(v), consts)
	resources := ktorResources(v, consts)
	var out []Route
	add := func(c scanCall, verb, prefix string, path, method readPath, fw Framework) {
		full := joinRoutePath(prefix, path.val)
		if full == "" {
			full = "/"
		}
		r := Route{Method: verb, Path: full, Framework: fw, Line: v.line(c.NameStart),
			Confidence: model.ConfidenceHigh, Unresolved: unreadNote(readPath{full: true}, path, method)}
		// The trailing lambda is the handler: it has no name, and without its
		// span nothing the lambda calls is attributed to the route.
		r.setInline(v.span(c.BlockOpen, c.BlockClose+1))
		out = append(out, r)
	}
	whole := readPath{full: true}
	for i, c := range calls {
		if c.RecvStart == c.NameStart && c.BlockOpen >= 0 && scopes[i].routing && c.Generic == "" {
			switch {
			case c.Name == "handle" && len(c.Args) == 0:
				// `route("/x") { handle { } }` answers every method.
				method := scopes[i].method
				read := method != "?"
				if !read {
					method = ""
				}
				if method == "" || httpMethods[method] {
					add(c, method, scopes[i].prefix, whole, readPath{full: read}, FrameworkKtor)
				}
				continue
			case (c.Name == "webSocket" || c.Name == "webSocketRaw") && len(c.Args) <= 2:
				path := whole
				if len(c.Args) > 0 {
					path = consts.path(v.arg(c.Args[0]))
				}
				add(c, "WS", scopes[i].prefix, path, whole, FrameworkWebSocket)
				continue
			}
		}
		verb := strings.ToUpper(c.Name)
		if !httpMethods[verb] || c.Name != strings.ToLower(c.Name) || c.RecvStart != c.NameStart || c.BlockOpen < 0 || len(c.Args) > 1 {
			continue
		}
		if !scopes[i].routing {
			continue
		}
		if c.Generic != "" {
			// get<Articles.Id> { }: the path is on the class.
			if len(c.Args) == 0 && ktorResourceImport.MatchString(src) {
				add(c, verb, scopes[i].prefix, ktorResourcePath(resources, strings.TrimSpace(c.Generic)), whole, FrameworkKtor)
			}
			continue
		}
		path := readPath{full: true}
		if len(c.Args) == 1 {
			path = consts.path(v.arg(c.Args[0]))
		}
		add(c, verb, scopes[i].prefix, path, whole, FrameworkKtor)
	}
	return out
}

var (
	ktorMethodName     = relazy.New(`^HttpMethod\s*\.\s*([A-Z][a-z]+)$`)
	ktorResourceImport = relazy.New(`(?m)^\s*import\s+io\.ktor\.(?:resources|server\.resources|locations|server\.locations)\.`)
	ktorResource       = relazy.New(`@Resource\s*\(`)
	ktorResourceClass  = relazy.New(`^\s*(?:@\w+(?:\([^)]*\))?\s*)*(?:(?:data|public|internal)\s+)*(?:class|object)\s+(\w+)\s*(\()?`)
	ktorParamType      = relazy.New(`:\s*([A-Z][\w.]*)`)
)

func ktorMethodOf(expr string) string {
	if m := ktorMethodName.FindStringSubmatch(strings.TrimSpace(expr)); m != nil {
		return strings.ToUpper(m[1])
	}
	return "?"
}

// ktorResourceDecl is one `@Resource("/x") class X`.
type ktorResourceDecl struct {
	path   readPath
	parent string // the resource class it is given as a parent, "" for none
}

// ktorResources reads the type-safe resource classes of a file, by their
// name with the classes around them: "Articles.Id".
func ktorResources(v *codeView, consts *constSet) map[string]ktorResourceDecl {
	out := map[string]ktorResourceDecl{}
	at := ktorResource.FindAllStringIndex(v.code, -1)
	if len(at) == 0 {
		return out
	}
	types, names := v.typeSpans()
	params := map[string][]string{}
	for _, m := range at {
		end, ok := v.pair[m[1]-1]
		if !ok {
			continue
		}
		cm := ktorResourceClass.FindStringSubmatchIndex(v.code[end+1:])
		if cm == nil {
			continue
		}
		name := v.code[end+1+cm[2] : end+1+cm[3]]
		if in := types.at(m[0]); in >= 0 {
			outer := names[types.spans[in].Start]
			for full := range out {
				if full == outer || strings.HasSuffix(full, "."+outer) {
					outer = full
					break
				}
			}
			name = outer + "." + name
		}
		args := v.splitArgs(m[1], end)
		d := ktorResourceDecl{path: readPath{val: UnreadPart}}
		if len(args) == 1 {
			d.path = consts.path(v.arg(args[0]))
		}
		out[name] = d
		if cm[4] >= 0 {
			if e, ok := v.pair[end+1+cm[4]]; ok {
				for _, p := range ktorParamType.FindAllStringSubmatch(v.code[end+1+cm[4]:e], -1) {
					params[name] = append(params[name], p[1])
				}
			}
		}
	}
	for name, d := range out {
		for _, p := range params[name] {
			for _, full := range []string{p, name[:strings.LastIndex(name, ".")+1] + p} {
				if _, ok := out[full]; ok && full != name {
					d.parent = full
				}
			}
		}
		out[name] = d
	}
	return out
}

// ktorResourcePath is a resource's path below its parents'. A class of
// another file is a path not read here.
func ktorResourcePath(resources map[string]ktorResourceDecl, name string) readPath {
	out := readPath{full: true}
	for i := 0; i < 16; i++ {
		d, ok := resources[name]
		if !ok {
			return readPath{val: joinRoutePath(UnreadPart, out.val)}
		}
		out.val, out.full = joinRoutePath(d.path.val, out.val), out.full && d.path.full
		if d.parent == "" {
			return out
		}
		name = d.parent
	}
	return readPath{val: UnreadPart}
}
