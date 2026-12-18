package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ---------------------------------------------------------------- C# Minimal APIs
//
// `app.MapGet("/x", handler)` and its siblings, read as call expressions: the
// handler is most often a lambda written across many lines, typed
// (`async Task<Results<Ok, NotFound>> (Db db, int id) =>`), and the old
// single-line reader stored the keyword `async` as its name. `app.Map("/",
// ...)`, the any-method form, and `MapMethods` were not read at all.

var csharpGroupDecl = relazy.New(`\b(\w+)\s*=\s*(\w+)\s*\.\s*MapGroup\s*\(\s*@?"([^"]*)"\s*\)`)

var csharpMapVerbs = map[string]string{
	"MapGet": "GET", "MapPost": "POST", "MapPut": "PUT", "MapPatch": "PATCH", "MapDelete": "DELETE",
	"Map": "", "MapMethods": "",
}

func extractCSharpMinimal(lines []string) []Route {
	src := strings.Join(lines, "\n")
	groupPrefixes := map[string]string{}
	for _, gm := range csharpGroupDecl.FindAllStringSubmatch(src, -1) {
		groupPrefixes[gm[1]] = joinRoutePath(groupPrefixes[gm[2]], gm[3])
	}
	v := newCodeView(src, scanCSharp)
	var out []Route
	for i, c := range v.allCalls() {
		verb, ok := csharpMapVerbs[c.Name]
		if !ok || c.RecvStart >= c.NameStart || len(c.Args) < 2 {
			continue
		}
		routePath, ok := v.literal(c.Args[0])
		if !ok {
			continue
		}
		methods := []string{verb}
		if c.Name == "MapMethods" {
			if len(c.Args) < 3 {
				continue
			}
			methods = nil
			for _, q := range quotedString.FindAllStringSubmatch(v.arg(c.Args[1]), -1) {
				if m := strings.ToUpper(q[1]); httpMethods[m] {
					methods = append(methods, m)
				}
			}
		}
		// The group prefix: a group variable, or MapGroup calls earlier in
		// the same chain (`app.MapGroup("/a").MapGet("/b", h)`).
		prefix := ""
		ch := v.chain(i)
		root := v.recv(v.calls[ch[0]])
		prefix = groupPrefixes[root]
		for _, j := range ch[:len(ch)-1] {
			g := v.calls[j]
			if g.Name == "MapGroup" && len(g.Args) == 1 {
				if p, ok := v.literal(g.Args[0]); ok {
					prefix = joinRoutePath(prefix, p)
				}
			}
		}
		if prefix != "" {
			routePath = joinRoutePath(prefix, routePath)
		} else if !strings.HasPrefix(routePath, "/") {
			routePath = "/" + routePath
		}
		last := c.Args[len(c.Args)-1]
		handler, inStart, inEnd := "", 0, 0
		if v.funcLiteral(last) {
			inStart, inEnd = v.inlineSpan(last)
		} else if t := strings.TrimSpace(v.arg(last)); csharpQualifiedName.MatchString(t) {
			handler = lastIdent(t)
		}
		for _, m := range methods {
			out = append(out, Route{
				Method: m, Path: routePath, Handler: handler,
				Framework: FrameworkCSharpMinimal, Line: v.line(c.NameStart),
				Confidence:  model.ConfidenceHigh,
				InlineStart: inStart, InlineEnd: inEnd,
			})
		}
	}
	return out
}

var csharpQualifiedName = relazy.New(`^[A-Za-z_]\w*(?:\.[A-Za-z_]\w*)*$`)
