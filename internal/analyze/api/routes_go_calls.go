package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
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
	type key struct {
		line int
		path string
	}
	spans := map[key]inlineAt{}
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
		spans[key{v.line(c.NameStart), p}] = v.inlineSpanAt(last)
	}
	for k := range routes {
		if routes[k].Handler != "func" {
			continue
		}
		routes[k].Handler = ""
		for p, span := range spans {
			if p.line == routes[k].Line && sameRouteTail(routes[k].Path, p.path) {
				routes[k].setInline(span)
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
