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
	spans := map[key][2]int{}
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
		s, e := v.inlineSpan(last)
		spans[key{v.line(c.NameStart), p}] = [2]int{s, e}
	}
	for k := range routes {
		if routes[k].Handler != "func" {
			continue
		}
		routes[k].Handler = ""
		for p, span := range spans {
			if p.line == routes[k].Line && (strings.HasSuffix(routes[k].Path, p.path) || strings.HasSuffix(p.path, routes[k].Path)) {
				routes[k].InlineStart, routes[k].InlineEnd = span[0], span[1]
			}
		}
	}
	return routes
}
