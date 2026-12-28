package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ---------------------------------------------------------------- Spring router functions
//
//	route().GET("/a", h::a).path("/p", b -> b.GET("/c", h::c)).build()
//	route(GET("/d"), h::d).andRoute(DELETE("/e").and(accept(JSON)), h::e)
//	router { "/api".nest { POST("/b", h::b) } }
//
// The verbs are functions written in capitals, so they are read only in a
// file that imports the package that has them.

var (
	springFnImport  = relazy.New(`(?m)^\s*import\s+(?:static\s+)?org\.springframework\.web\.(?:reactive|servlet)\.function\.`)
	springFnHandler = relazy.New(`::\s*(\w+)$`)
	springFnBefore  = relazy.New(`"([^"\\]*)"\s*\.\s*$`)
)

func extractSpringFunctions(lines []string, kotlin bool) []Route {
	src := strings.Join(lines, "\n")
	if !springFnImport.MatchString(src) {
		return nil
	}
	lang := scanJava
	if kotlin {
		lang = scanKotlin
	}
	v := newCodeView(src, lang)
	calls := v.allCalls()
	consts := readConsts(v)

	// within reports whether c is in an argument of p after its first, or in
	// the block written after it.
	within := func(p, c scanCall) bool {
		return p.BlockOpen >= 0 && c.NameStart > p.BlockOpen || len(p.Args) > 1 && c.NameStart >= p.Args[1].Start
	}
	// predicatePath is the path a predicate asks for, "" when it asks for none.
	predicatePath := func(a scanArg) string {
		p := ""
		for _, c := range calls {
			if c.NameStart >= a.Start && c.NameStart < a.End && (c.Name == "path" || c.Name == "pathPrefix") && len(c.Args) == 1 {
				p = joinRoutePath(p, consts.path(v.arg(c.Args[0])).val)
			}
		}
		return p
	}
	prefixes := make([]string, len(calls))
	routing := make([]bool, len(calls))
	for i, c := range calls {
		if c.Parent < 0 || c.Parent >= i {
			continue
		}
		p := calls[c.Parent]
		prefix := prefixes[c.Parent]
		routing[i] = routing[c.Parent] || (p.Name == "router" || p.Name == "coRouter") && p.BlockOpen >= 0 && c.NameStart > p.BlockOpen
		if within(p, c) {
			switch {
			case p.Name == "path" && len(p.Args) == 2:
				prefix = joinRoutePath(prefix, consts.path(v.arg(p.Args[0])).val)
			case (p.Name == "nest" || p.Name == "andNest") && len(p.Args) == 2:
				prefix = joinRoutePath(prefix, predicatePath(p.Args[0]))
			case p.Name == "nest" && p.BlockOpen >= 0:
				// Kotlin: "/api".nest { }, path("/api").nest { }.
				if m := springFnBefore.FindStringSubmatch(v.src[max(0, p.NameStart-300):p.NameStart]); m != nil {
					prefix = joinRoutePath(prefix, consts.path(`"`+m[1]+`"`).val)
				} else if p.RecvStart < p.NameStart {
					prefix = joinRoutePath(prefix, predicatePath(scanArg{p.RecvStart, p.NameStart}))
				}
			}
		}
		prefixes[i] = prefix
	}
	var out []Route
	for i, c := range calls {
		if !httpMethods[c.Name] || len(c.Args) == 0 && c.BlockOpen < 0 {
			continue
		}
		path := readPath{full: true}
		var handler scanArg
		switch bare := c.RecvStart == c.NameStart || strings.HasSuffix(v.recv(c), "RequestPredicates"); {
		case kotlin && bare && routing[i]:
			if len(c.Args) > 0 {
				path = consts.path(v.arg(c.Args[0]))
			}
			if c.BlockOpen >= 0 {
				handler = scanArg{c.BlockOpen, c.BlockClose + 1}
			} else if len(c.Args) > 1 {
				handler = c.Args[len(c.Args)-1]
			} else {
				continue // a predicate of its own
			}
		case bare:
			// route(GET("/d"), h::d)
			if len(c.Args) != 1 || c.Parent < 0 {
				continue
			}
			p := calls[c.Parent]
			if p.Name != "route" && p.Name != "andRoute" || len(p.Args) != 2 || c.NameStart >= p.Args[0].End {
				continue
			}
			path, handler = consts.path(v.arg(c.Args[0])), p.Args[1]
		case len(c.Args) >= 2:
			path, handler = consts.path(v.arg(c.Args[0])), c.Args[len(c.Args)-1]
		default:
			continue
		}
		full := joinRoutePath(prefixes[i], path.val)
		if full == "" {
			full = "/"
		}
		r := Route{Method: c.Name, Path: full, Framework: FrameworkSpring, Line: v.line(c.NameStart),
			Confidence: model.ConfidenceHigh, Unresolved: unreadNote(readPath{full: true}, path, readPath{full: true})}
		if m := springFnHandler.FindStringSubmatch(strings.TrimSpace(v.arg(handler))); m != nil {
			r.Handler = m[1]
		} else if v.code[handler.Start] == '{' || v.funcLiteral(handler) {
			r.setInline(v.inlineSpanAt(handler))
		}
		out = append(out, r)
	}
	return out
}
