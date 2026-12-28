package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ---------------------------------------------------------------- Vapor (Swift)
//
// Vapor spells a path as separate string segments: `app.get("users", ":id")`
// is GET /users/:id. `let api = app.grouped("api")` and `app.group("api") {
// api in ... }` make builders whose routes share the prefix; a non-string
// argument to either is middleware and adds nothing. A path segment held in a
// constant is read from it; one in some other expression leaves the route
// out, since it may be no path at all.
//
// Routes on `app` (or a group rooted at it) have every prefix in view:
// ConfidenceHigh. Routes in a RouteCollection's boot(routes:) are registered
// by `app.register(collection:)` on a builder this file may not show:
// ConfidenceMedium. VaporRouters says where each collection is registered, and
// pipeline/nativemounts.go joins the two.

var (
	vaporImport     = relazy.New(`(?m)^\s*import\s+Vapor\b`)
	vaporAssigned   = relazy.New(`\b(?:let|var)\s+(\w+)\s*(?::\s*(?:any\s+)?\w+\s*)?=\s*(?:try\s+)?$`)
	vaporParam      = relazy.New(`\b(\w+)\s*:\s*(?:(?:any|some)\s+)?(?:Vapor\.)?(RoutesBuilder|Application|Routes)\b`)
	vaporFunc       = relazy.New(`\bfunc\s+(\w+)\s*(?:<[^{(]*>)?\s*\(`)
	vaporBlockParam = relazy.New(`^\{\s*(?:\[[^\]]*\]\s*)?\(?\s*(\w+)\s*(?::[^)]*)?\)?\s*(?:(?:throws\s*)?->\s*\w+\s*)?in\b`)
	vaporCollection = relazy.New(`\b(?:struct|class|extension|actor|enum)\s+(\w+)[^{]*:[^{]*\bRouteCollection\b[^{]*\{`)
	vaporMade       = relazy.New(`^(?:\w+\s*\.\s*)*([A-Z]\w*)\s*\(`)
	vaporLabel      = relazy.New(`^(\w+)\s*:\s*`)
	vaporHandler    = relazy.New(`^(?:self\s*\.\s*)?(?:\w+\s*\.\s*)*(\w+)$`)
	vaporPathName   = relazy.New(`^[A-Z]\w*(?:\.\w+)+$`)
	vaporInText     = relazy.New(`\\\(\s*([A-Za-z_][\w.]*)\s*\)`)
)

var vaporVerbs = map[string]string{
	"get": "GET", "post": "POST", "put": "PUT", "patch": "PATCH", "delete": "DELETE",
}

// vaporBuilder is a routes builder a name stands for within a stretch of the
// file.
type vaporBuilder struct {
	name, prefix string
	app          bool // every prefix is in view
	param        bool // handed to a function: what serves it is elsewhere
	from, to     int
}

type vaporReader struct {
	v      *codeView
	calls  []scanCall
	consts *FileConsts
	bound  []vaporBuilder
}

func newVaporReader(src string) *vaporReader {
	r := &vaporReader{v: newCodeView(src, scanKotlin), consts: ReadFileConsts("a.swift", src)}
	r.calls = r.v.allCalls()
	all := len(src)
	r.bound = []vaporBuilder{{name: "app", app: true, to: all}, {name: "routes", param: true, to: all}}
	for _, m := range vaporFunc.FindAllStringSubmatchIndex(r.v.code, -1) {
		end, ok := r.v.pair[m[1]-1]
		if !ok {
			continue
		}
		open := bodyOpen(r.v.code, end, "{")
		if open < 0 {
			continue
		}
		body, ok := r.v.pair[open]
		if !ok {
			continue
		}
		for _, p := range vaporParam.FindAllStringSubmatch(r.v.code[m[1]:end], -1) {
			app := p[2] == "Application"
			r.bound = append(r.bound, vaporBuilder{name: p[1], app: app, param: !app, from: open, to: body})
		}
	}
	// A call that makes a builder comes before those that use it.
	for i, c := range r.calls {
		if c.Name != "grouped" && c.Name != "group" || c.RecvStart >= c.NameStart {
			continue
		}
		b, ok := r.builder(i)
		if !ok {
			continue
		}
		if c.Name == "group" {
			if c.BlockOpen < 0 {
				continue
			}
			b.name, b.from, b.to = "$0", c.BlockOpen, c.BlockClose
			if m := vaporBlockParam.FindStringSubmatch(r.v.code[c.BlockOpen:c.BlockClose]); m != nil {
				b.name = m[1]
			}
		} else {
			m := vaporAssigned.FindStringSubmatch(r.v.code[max(0, c.RecvStart-200):c.RecvStart])
			if m == nil {
				continue
			}
			b.name, b.from, b.to = m[1], c.Close, r.blockEnd(c.Close)
		}
		r.bound = append(r.bound, b)
	}
	return r
}

// blockEnd is where the braces around an offset close.
func (r *vaporReader) blockEnd(at int) int {
	depth := 0
	for i := at; i < len(r.v.code); i++ {
		switch r.v.code[i] {
		case '{':
			depth++
		case '}':
			if depth--; depth < 0 {
				return i
			}
		}
	}
	return len(r.v.code)
}

// receiver is the builder a call is made on.
func (r *vaporReader) receiver(i int) (vaporBuilder, bool) {
	c := r.calls[i]
	if c.Prev >= 0 && c.Prev < i {
		if r.calls[c.Prev].Name != "grouped" {
			return vaporBuilder{}, false
		}
		return r.builder(c.Prev)
	}
	name := strings.TrimPrefix(r.v.recv(c), "self.")
	for k := len(r.bound) - 1; k >= 0; k-- {
		if b := r.bound[k]; b.name == name && b.from <= c.NameStart && c.NameStart < b.to {
			return b, true
		}
	}
	return vaporBuilder{}, false
}

// builder is the one a grouped or group call makes.
func (r *vaporReader) builder(i int) (vaporBuilder, bool) {
	b, ok := r.receiver(i)
	if !ok {
		return b, false
	}
	var segs []string
	for _, a := range r.calls[i].Args {
		expr := strings.TrimSpace(r.v.arg(a))
		if s, ok := r.segment(expr); ok {
			segs = append(segs, s.val)
		} else if jsPrefixName.MatchString(expr) {
			segs = append(segs, UnreadPart) // a path in a value; any other expression is middleware
		}
	}
	b.prefix = joinRoutePath(b.prefix, strings.Join(segs, "/"))
	return b, true
}

// segment reads one path argument. ok is false for one that may be no path.
func (r *vaporReader) segment(expr string) (readPath, bool) {
	none := func(string) (string, bool) { return "", false }
	if len(expr) >= 2 && expr[0] == '"' && expr[len(expr)-1] == '"' {
		out := readPath{full: true}
		out.val = vaporInText.ReplaceAllStringFunc(expr[1:len(expr)-1], func(m string) string {
			if v, ok := r.consts.Value(vaporInText.FindStringSubmatch(m)[1], none); ok {
				return v
			}
			out.full = false
			return UnreadPart
		})
		if strings.ContainsAny(out.val, "\\\"") {
			return readPath{val: UnreadPart}, true
		}
		return out, true
	}
	if v, ok := r.consts.Value(expr, none); ok {
		return readPath{val: v, full: true}, true
	}
	if vaporPathName.MatchString(expr) {
		return readPath{val: UnreadPart}, true
	}
	return readPath{}, false
}

// route reads a call as a route, with the builder it is registered on.
func (r *vaporReader) route(i int) (Route, vaporBuilder, bool) {
	c := r.calls[i]
	verb, isVerb := vaporVerbs[c.Name]
	args := c.Args
	fw := FrameworkVapor
	switch {
	case c.RecvStart >= c.NameStart:
		return Route{}, vaporBuilder{}, false
	case isVerb:
	case c.Name == "webSocket":
		verb, fw = "WS", FrameworkWebSocket
	case c.Name == "on" && len(args) > 0:
		if verb = strings.TrimPrefix(strings.TrimSpace(r.v.arg(args[0])), "."); !httpMethods[verb] {
			return Route{}, vaporBuilder{}, false
		}
		args = args[1:]
	default:
		return Route{}, vaporBuilder{}, false
	}
	b, ok := r.receiver(i)
	if !ok {
		return Route{}, b, false
	}
	out := Route{Method: verb, Framework: fw, Line: r.v.line(c.NameStart), Confidence: model.ConfidenceMedium}
	if b.app {
		out.Confidence = model.ConfidenceHigh
	}
	path := readPath{full: true}
	var segs []string
	for _, a := range args {
		expr := strings.TrimSpace(r.v.arg(a))
		if m := vaporLabel.FindStringSubmatch(expr); m != nil {
			// body:, on: and other labelled options are not path segments.
			if h := vaporHandler.FindStringSubmatch(expr[len(m[0]):]); m[1] == "use" && h != nil {
				out.Handler = h[1]
			}
			continue
		}
		s, ok := r.segment(expr)
		if !ok {
			return Route{}, b, false
		}
		path.full = path.full && s.full
		if s.val != "" {
			segs = append(segs, s.val)
		}
	}
	path.val = strings.Join(segs, "/")
	out.Path = joinRoutePath(b.prefix, "/"+path.val)
	out.Unresolved = unreadNote(readPath{full: true}, path, readPath{full: true})
	return out, b, true
}

func extractVapor(lines []string) []Route {
	src := strings.Join(lines, "\n")
	if !vaporImport.MatchString(src) {
		return nil
	}
	r := newVaporReader(src)
	var out []Route
	for i := range r.calls {
		if route, _, ok := r.route(i); ok {
			out = append(out, route)
		}
	}
	return out
}

// VaporRouters reads the route collections of a file and where it registers
// others.
func VaporRouters(src []byte) NativeRouters {
	out := NativeRouters{Nodes: map[string]bool{}, Routes: map[int]string{}, Unserved: map[int]bool{}}
	if !vaporImport.Match(src) {
		return out
	}
	r := newVaporReader(string(src))
	var spans []scanArg
	var names []string
	for _, m := range vaporCollection.FindAllStringSubmatchIndex(r.v.code, -1) {
		if end, ok := r.v.pair[m[1]-1]; ok {
			spans = append(spans, scanArg{m[1], end})
			names = append(names, r.v.code[m[2]:m[3]])
			out.Nodes[names[len(names)-1]] = true
		}
	}
	types := newNestedSpans(spans)
	in := func(at int, b vaporBuilder) string {
		if k := types.at(at); k >= 0 && b.param {
			return names[k]
		}
		return ""
	}
	for i, c := range r.calls {
		if route, b, ok := r.route(i); ok {
			if node := in(c.NameStart, b); node != "" {
				out.Routes[route.Line] = node
				out.Unserved[route.Line] = true
			}
			continue
		}
		if c.Name != "register" || c.RecvStart >= c.NameStart || len(c.Args) != 1 {
			continue
		}
		expr, ok := strings.CutPrefix(strings.TrimSpace(r.v.arg(c.Args[0])), "collection:")
		if !ok {
			continue
		}
		made := vaporMade.FindStringSubmatch(strings.TrimSpace(expr))
		b, known := r.receiver(i)
		if made == nil || !known {
			continue
		}
		out.Mounts = append(out.Mounts, NativeMount{Parent: in(c.NameStart, b), Child: made[1], Prefix: b.prefix, Line: r.v.line(c.NameStart)})
	}
	return out
}
