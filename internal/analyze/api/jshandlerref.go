package api

import (
	"github.com/sutrakam/graphlume/internal/relazy"
	"strings"
)

// JSHandlerRef is a route whose handler is a name written in the route file,
// `ctrl.comments.get` or `getUser`, rather than a function written in place.
type JSHandlerRef struct {
	Line int
	// Expr is the handler as written, wrappers removed: `ctrl.comments.get`
	// for `asyncHandler(ctrl.comments.get)`.
	Expr string
}

// JSHandlerRefs lists the named handlers of a JS/TS file's routes, so a pass
// that sees the whole run can follow the name through the file's imports to
// the function it is.
func JSHandlerRefs(src []byte) []JSHandlerRef {
	s := string(src)
	v := newCodeView(s, scanJS)
	calls := v.allCalls()
	var out []JSHandlerRef
	for _, rc := range expressRouteCalls(s) {
		if rc.Route.InlineStart > 0 || rc.Route.Handler == "" {
			continue
		}
		for _, c := range calls {
			if v.line(c.NameStart) != rc.Line || len(c.Args) < 2 {
				continue
			}
			if verb, ok := expressVerbs[c.Name]; !ok || verb != rc.Route.Method {
				continue
			}
			if e := expressHandlerExpr(v, c.Args[len(c.Args)-1], 2); e != "" && lastIdent(e) == rc.Route.Handler {
				out = append(out, JSHandlerRef{Line: rc.Line, Expr: e})
				break
			}
		}
	}
	return out
}

// expressHandlerExpr is expressHandler's name with its qualifier kept.
func expressHandlerExpr(v *codeView, a scanArg, depth int) string {
	t := strings.TrimSpace(v.arg(a))
	if jsIdentPath.MatchString(t) {
		return strings.TrimPrefix(t, "this.")
	}
	if depth == 0 {
		return ""
	}
	if open := strings.Index(t, "("); open > 0 && strings.HasSuffix(strings.TrimSpace(t[:open]), ".bind") {
		callee := strings.TrimSuffix(strings.TrimSpace(t[:open]), ".bind")
		if jsIdentPath.MatchString(callee) {
			return callee
		}
		return ""
	}
	for _, c := range v.calls {
		if c.Close == a.End-1 && c.RecvStart >= a.Start && len(c.Args) > 0 {
			return expressHandlerExpr(v, c.Args[len(c.Args)-1], depth-1)
		}
	}
	return ""
}

var jsObjectKey = relazy.New(`(?:^|[\s,{(])([A-Za-z_$][\w$]*)\s*:\s*\{`)

// JSObjectSpans lists the line spans of the object literals a file writes
// as a property's value (`comments: { ... }`), by the property name. A method
// defined in one is reached as `exported.comments.get`, not `exported.get`.
func JSObjectSpans(src []byte) map[string][][2]int {
	s := string(src)
	v := newCodeView(s, scanJS)
	out := map[string][][2]int{}
	for _, m := range jsObjectKey.FindAllStringSubmatchIndex(v.code, -1) {
		open := m[1] - 1
		depth := 0
		for k := open; k < len(v.code); k++ {
			switch v.code[k] {
			case '{':
				depth++
			case '}':
				depth--
			}
			if depth == 0 {
				name := v.code[m[2]:m[3]]
				out[name] = append(out[name], [2]int{v.line(open), v.line(k)})
				break
			}
		}
	}
	return out
}
