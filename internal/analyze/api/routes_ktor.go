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
			}
		}
		if f := bodies.at(c.NameStart); f >= 0 {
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
	var out []Route
	for i, c := range calls {
		verb := strings.ToUpper(c.Name)
		if !httpMethods[verb] || c.Name != strings.ToLower(c.Name) || c.RecvStart != c.NameStart || c.BlockOpen < 0 || len(c.Args) > 1 || c.Generic != "" {
			continue
		}
		if !scopes[i].routing {
			continue
		}
		path := readPath{full: true}
		if len(c.Args) == 1 {
			path = consts.path(v.arg(c.Args[0]))
		}
		full := joinRoutePath(scopes[i].prefix, path.val)
		if full == "" {
			full = "/"
		}
		r := Route{Method: verb, Path: full, Framework: FrameworkKtor, Line: v.line(c.NameStart),
			Confidence: model.ConfidenceHigh, Unresolved: unreadNote(readPath{full: true}, path, readPath{full: true})}
		// The trailing lambda is the handler: it has no name, and without its
		// span nothing the lambda calls is attributed to the route.
		r.setInline(v.span(c.BlockOpen, c.BlockClose+1))
		out = append(out, r)
	}
	return out
}
