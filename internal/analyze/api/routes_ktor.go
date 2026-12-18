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
	// routing { ... } and `fun Route.users() {` open a routing scope.
	ktorRoutingOpen = relazy.New(`^(?:routing|fun\s+(?:Route|Routing)\.\w+\s*\([^)]*\)(?:\s*:\s*\w+)?)\s*\{`)
	ktorRouteOpen   = relazy.New(`^route\s*\(\s*"([^"]*)"[^)]*\)\s*\{`)
	// A verb at the start of a statement, with or without a path.
	ktorVerb = relazy.New(`^(get|post|put|patch|delete)\s*(?:\(\s*"([^"]*)"\s*\))?\s*\{`)
)

type ktorFrame struct {
	closeDepth int
	prefix     string
	routing    bool
}

// extractKtor reads `routing { get("/x") { } }` trees, composing the path of
// each nested `route("/p") { }`. A verb call outside a routing scope is an
// ordinary function call and yields nothing.
func extractKtor(lines []string) []Route {
	if !ktorImport.MatchString(strings.Join(lines, "\n")) {
		return nil
	}
	var (
		out    []Route
		frames []ktorFrame
		depth  int
	)
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if j := strings.Index(line, "//"); j >= 0 && !strings.Contains(line[:j], `"`) {
			line = strings.TrimSpace(line[:j])
		}
		if line == "" {
			continue
		}
		var cur ktorFrame
		if n := len(frames); n > 0 {
			cur = frames[n-1]
		}
		next := ktorFrame{closeDepth: depth, prefix: cur.prefix, routing: cur.routing}
		opens := false
		switch {
		case ktorRoutingOpen.MatchString(line):
			next.routing, opens = true, true
		case cur.routing && ktorRouteOpen.MatchString(line):
			m := ktorRouteOpen.FindStringSubmatch(line)
			next.prefix = joinRoutePath(cur.prefix, m[1])
			opens = true
		case cur.routing && ktorVerb.MatchString(line):
			m := ktorVerb.FindStringSubmatch(line)
			path := joinRoutePath(cur.prefix, m[2])
			if path == "" {
				path = "/"
			}
			out = append(out, Route{
				Method: strings.ToUpper(m[1]), Path: path,
				Framework: FrameworkKtor, Line: i + 1, Confidence: model.ConfidenceHigh,
			})
		}
		delta := strings.Count(line, "{") - strings.Count(line, "}")
		if opens && delta > 0 || (!opens && delta > 0) {
			frames = append(frames, next)
		}
		depth += delta
		for len(frames) > 0 && depth <= frames[len(frames)-1].closeDepth {
			frames = frames[:len(frames)-1]
		}
	}
	ktorHandlerSpans(lines, out)
	return out
}

// ktorHandlerSpans gives each route the line span of its trailing lambda,
// the handler: a Ktor handler has no name, and without its span nothing the
// lambda calls is attributed to the route.
func ktorHandlerSpans(lines []string, routes []Route) {
	if len(routes) == 0 {
		return
	}
	v := newCodeView(strings.Join(lines, "\n"), scanKotlin)
	byLine := map[int]scanCall{}
	for _, c := range v.allCalls() {
		if c.BlockOpen >= 0 && c.RecvStart == c.NameStart {
			if _, verb := expressVerbs[c.Name]; verb {
				byLine[v.line(c.NameStart)] = c
			}
		}
	}
	for k := range routes {
		if c, ok := byLine[routes[k].Line]; ok {
			routes[k].InlineStart, routes[k].InlineEnd = v.line(c.BlockOpen), v.line(c.BlockClose)
		}
	}
}
