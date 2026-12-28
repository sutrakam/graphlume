package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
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
	if !strings.Contains(src, "route(") && (!actixFile || !strings.Contains(src, "resource(")) {
		return nil
	}
	v := newCodeView(src, scanRust)
	calls := v.allCalls()
	consts := readConsts(v)
	first := v.firsts()
	prefixes := rustBuilderPrefixes(v, consts)
	within := map[int][]int{} // the calls written directly in each call
	for i, c := range calls {
		within[c.Parent] = append(within[c.Parent], i)
	}
	var out []Route
	for i, c := range calls {
		if c.RecvStart >= c.NameStart {
			continue
		}
		if res := calls[first[i]]; actixFile && c.Name == "to" && len(c.Args) == 1 && res.Name == "resource" && len(res.Args) == 1 {
			// web::resource("/x").to(h) answers every method.
			for _, path := range consts.pathList(v.arg(res.Args[0])) {
				r := rustRoute("", prefixes[i], path, FrameworkRustActix, v.line(c.NameStart))
				var in inlineAt
				r.Handler, in = rustBuilderHandler(v, c.Args[0])
				r.setInline(in)
				out = append(out, r)
			}
			continue
		}
		if c.Name != "route" {
			continue
		}
		var paths []readPath
		var method scanArg
		switch len(c.Args) {
		case 2:
			paths, method = []readPath{consts.path(v.arg(c.Args[0]))}, c.Args[1]
		case 1:
			// Actix `web::resource("/x").route(web::get().to(h))`: the path
			// is the resource's.
			res := calls[first[i]]
			if res.Name != "resource" || len(res.Args) != 1 {
				continue
			}
			paths, method = consts.pathList(v.arg(res.Args[0])), c.Args[0]
		default:
			continue
		}
		line := v.line(c.NameStart)
		add := func(verb string, fw Framework, handler scanArg) {
			for _, path := range paths {
				r := rustRoute(verb, prefixes[i], path, fw, line)
				var in inlineAt
				r.Handler, in = rustBuilderHandler(v, handler)
				r.setInline(in)
				out = append(out, r)
			}
		}
		for _, k := range within[i] {
			m := calls[k]
			if m.Open < method.Start || m.Close >= method.End {
				continue
			}
			switch {
			case m.Name == "to" && m.Prev >= 0 && len(m.Args) == 1:
				// Actix: get().to(handler), web::get().to(handler).
				verb, ok := rustVerbs[calls[m.Prev].Name]
				if !ok || len(calls[m.Prev].Args) != 0 {
					continue
				}
				add(verb, FrameworkRustActix, m.Args[0])
			case m.Name == "on" && len(m.Args) == 2 && !actixFile:
				// Axum: on(MethodFilter::GET.or(MethodFilter::POST), handler).
				for _, f := range rustMethodFilter.FindAllStringSubmatch(v.arg(m.Args[0]), -1) {
					if httpMethods[f[1]] {
						add(f[1], FrameworkRustAxum, m.Args[1])
					}
				}
			case m.Name == "any" && len(m.Args) == 1 && !actixFile:
				add("", FrameworkRustAxum, m.Args[0])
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
				add(verb, fw, m.Args[0])
			}
		}
	}
	return out
}

var rustMethodFilter = relazy.New(`\bMethodFilter\s*::\s*([A-Z]+)\b`)

func rustRoute(verb, prefix string, path readPath, fw Framework, line int) Route {
	full := joinRoutePath(prefix, path.val)
	if full == "" {
		full = "/"
	}
	return Route{Method: verb, Path: full, Framework: fw, Line: line, Confidence: model.ConfidenceHigh,
		Unresolved: unreadNote(readPath{full: true}, path, readPath{full: true})}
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

// rustBuilderPrefixes composes the prefixes each call sits under: the
// web::scope its chain starts from, and, walking outwards, every scope whose
// .service(...) holds it and every Axum .nest("/p", ...) holding it. A call is
// always after the one it is written in, so that one's prefix is known.
func rustBuilderPrefixes(v *codeView, consts *constSet) []string {
	calls := v.calls
	out := make([]string, len(calls))
	for i, head := range v.firsts() {
		if head != i {
			out[i] = out[head]
			continue
		}
		first, prefix := calls[i], ""
		// The call whose arguments hold this chain: a .service(...) of an
		// outer scope, or a .nest("/p", ...). A .nest on the chain itself
		// prefixes the router it mounts, not this route.
		if first.Parent >= 0 && first.Parent < i {
			prefix = out[first.Parent]
			pc := calls[first.Parent]
			if pc.Name == "nest" && len(pc.Args) == 2 && pc.Args[1].Start <= first.RecvStart {
				prefix = joinRoutePath(prefix, consts.path(v.arg(pc.Args[0])).val)
			}
		}
		if first.Name == "scope" && len(first.Args) == 1 {
			prefix = joinRoutePath(prefix, consts.path(v.arg(first.Args[0])).val)
		}
		out[i] = prefix
	}
	return out
}
