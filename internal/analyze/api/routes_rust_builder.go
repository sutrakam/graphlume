package api

import (
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// ---------------------------------------------------------------- Rust builders
//
// Axum and Actix declare routes with builder calls:
//
//	Router::new().route(
//	    "/api/articles/:slug/comments/:comment_id",
//	    delete(delete_comment),
//	)
//	web::scope("/api").service(web::scope("/tags").route("", get().to(tag::index)))
//
// rustfmt puts a long call's path on its own line, and the old reader matched
// `.route("` on one line, so those Axum routes did not exist; Actix's builder
// (`get().to(h)`, nested `web::scope`) was not read at all. Both are read here
// as call expressions: the path is the route call's first argument, the
// prefix comes from the enclosing scopes and nests, the verbs and handlers
// from the method router in the second argument.

var rustVerbs = map[string]string{
	"get": "GET", "post": "POST", "put": "PUT", "patch": "PATCH", "delete": "DELETE",
}

func extractRustBuilder(lines []string, actixFile bool) []Route {
	src := strings.Join(lines, "\n")
	if !strings.Contains(src, "route(") {
		return nil
	}
	v := newCodeView(src, scanRust)
	calls := v.allCalls()
	consts := readConsts(v)
	var out []Route
	for i, c := range calls {
		if c.Name != "route" || c.RecvStart >= c.NameStart {
			continue
		}
		var path readPath
		var method scanArg
		switch len(c.Args) {
		case 2:
			path, method = consts.path(v.arg(c.Args[0])), c.Args[1]
		case 1:
			// Actix `web::resource("/x").route(web::get().to(h))`: the path
			// is the resource's.
			ch := v.chain(i)
			first := calls[ch[0]]
			if first.Name != "resource" || len(first.Args) != 1 {
				continue
			}
			path, method = consts.path(v.arg(first.Args[0])), c.Args[0]
		default:
			continue
		}
		prefix := rustBuilderPrefix(v, i, consts)
		full := joinRoutePath(prefix, path.val)
		note := unreadNote(readPath{full: true}, path, readPath{full: true})
		if full == "" {
			full = "/"
		}
		line := v.line(c.NameStart)
		for _, m := range calls {
			if m.Parent != i || m.Open < method.Start || m.Close >= method.End {
				continue
			}
			switch {
			case m.Name == "to" && m.Prev >= 0 && len(m.Args) == 1:
				// Actix: get().to(handler), web::get().to(handler).
				verb, ok := rustVerbs[calls[m.Prev].Name]
				if !ok || len(calls[m.Prev].Args) != 0 {
					continue
				}
				r := Route{Method: verb, Path: full, Framework: FrameworkRustActix, Line: line,
					Confidence: model.ConfidenceHigh, Unresolved: note}
				var in inlineAt
				r.Handler, in = rustBuilderHandler(v, m.Args[0])
				r.setInline(in)
				out = append(out, r)
			case len(m.Args) == 1:
				// Axum: get(handler).post(other), axum::routing::get(h).
				verb, ok := rustVerbs[m.Name]
				if !ok {
					continue
				}
				fw := FrameworkRustAxum
				if actixFile {
					fw = FrameworkRustActix
				}
				r := Route{Method: verb, Path: full, Framework: fw, Line: line,
					Confidence: model.ConfidenceHigh, Unresolved: note}
				var in inlineAt
				r.Handler, in = rustBuilderHandler(v, m.Args[0])
				r.setInline(in)
				out = append(out, r)
			}
		}
	}
	return out
}

// rustBuilderHandler names a handler argument, or gives a closure's span.
func rustBuilderHandler(v *codeView, a scanArg) (string, inlineAt) {
	if v.funcLiteral(a) {
		return "", v.inlineSpanAt(a)
	}
	t := strings.TrimSpace(v.arg(a))
	for _, r := range t {
		if r != ':' && r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return "", inlineAt{}
		}
	}
	// A module path (`app::features::tag::controllers::index`) is kept whole:
	// the handler binder maps the module to its file, where the bare name
	// (every controller module has an index) would be ambiguous.
	if strings.Contains(t, "::") {
		return strings.TrimPrefix(t, "crate::"), inlineAt{}
	}
	return lastPathIdent(t), inlineAt{}
}

// rustBuilderPrefix composes the prefixes a route call sits under: the
// web::scope its chain starts from, and, walking outwards, every scope whose
// .service(...) holds it and every Axum .nest("/p", ...) holding it.
func rustBuilderPrefix(v *codeView, i int, consts *constSet) string {
	calls := v.calls
	var parts []string
	cur := i
	for guard := 0; cur >= 0 && guard < 64; guard++ {
		ch := v.chain(cur)
		first := calls[ch[0]]
		if first.Name == "scope" && len(first.Args) == 1 {
			parts = append(parts, consts.path(v.arg(first.Args[0])).val)
		}
		// The call whose arguments hold this chain: a .service(...) of an
		// outer scope, or a .nest("/p", ...). A .nest on the chain itself
		// prefixes the router it mounts, not this route.
		parent := first.Parent
		if parent < 0 {
			break
		}
		pc := calls[parent]
		if pc.Name == "nest" && len(pc.Args) == 2 && pc.Args[1].Start <= first.RecvStart {
			parts = append(parts, consts.path(v.arg(pc.Args[0])).val)
		}
		cur = parent
	}
	prefix := ""
	for k := len(parts) - 1; k >= 0; k-- {
		prefix = joinRoutePath(prefix, parts[k])
	}
	return prefix
}
