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

var csharpGroupDecl = relazy.New(`\b(\w+)\s*=\s*(\w+)\s*\.\s*MapGroup\s*\(`)

var csharpMapVerbs = map[string]string{
	"MapGet": "GET", "MapPost": "POST", "MapPut": "PUT", "MapPatch": "PATCH", "MapDelete": "DELETE",
	"Map": "", "MapMethods": "",
}

func extractCSharpMinimal(lines []string) []Route {
	src := strings.Join(lines, "\n")
	v := newCodeView(src, scanCSharp)
	consts := readConsts(v)
	groupPrefixes := map[string]string{}
	for _, gm := range csharpGroupDecl.FindAllStringSubmatchIndex(v.code, -1) {
		if end, ok := v.pair[gm[1]-1]; ok {
			groupPrefixes[src[gm[2]:gm[3]]] = joinRoutePath(groupPrefixes[src[gm[4]:gm[5]]], consts.path(v.text(gm[1], end)).val)
		}
	}
	var out []Route
	for i, c := range v.allCalls() {
		verb, ok := csharpMapVerbs[c.Name]
		if !ok || c.RecvStart >= c.NameStart || len(c.Args) < 2 {
			continue
		}
		pattern := consts.path(v.arg(c.Args[0]))
		if !pattern.full && c.Name == "Map" {
			continue // an object mapper's Map(source, target), as likely as a route
		}
		routePath := pattern.val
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
				prefix = joinRoutePath(prefix, consts.path(v.arg(g.Args[0])).val)
			}
		}
		if prefix != "" {
			routePath = joinRoutePath(prefix, routePath)
		} else if !strings.HasPrefix(routePath, "/") {
			routePath = "/" + routePath
		}
		last := c.Args[len(c.Args)-1]
		handler, inline := "", inlineAt{}
		if v.funcLiteral(last) {
			inline = v.inlineSpanAt(last)
		} else if t := strings.TrimSpace(v.arg(last)); csharpQualifiedName.MatchString(t) {
			handler = lastIdent(t)
		}
		for _, m := range methods {
			r := Route{
				Method: m, Path: routePath, Handler: handler,
				Framework: FrameworkCSharpMinimal, Line: v.line(c.NameStart),
				Confidence: model.ConfidenceHigh,
				Unresolved: unreadNote(readPath{full: true}, pattern, readPath{full: true}),
			}
			r.setInline(inline)
			out = append(out, r)
		}
	}
	return out
}

var csharpQualifiedName = relazy.New(`^[A-Za-z_]\w*(?:\.[A-Za-z_]\w*)*$`)
