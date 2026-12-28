package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// # Rust and Kotlin routes mounted by name
//
// Actix, Axum, Rocket and Ktor each let a route be written in one function
// and served under a prefix another one chooses. Extract composes the
// prefixes written around a route; the ones given to it by name are read here
// and joined by the pass that sees the whole run.

// NativeMount is one place a router, a handler or a routing function is
// served from.
type NativeMount struct {
	// Parent is the node the mount is written in, Child the one it names.
	Parent, Child string
	// Module is the module path Child was named through, as "a/b", or "".
	Module string
	Prefix string
	Line   int
}

// NativeRouters is what one Rust or Kotlin file says about its routes'
// prefixes. A node is a function, or "function/variable" for a router bound
// in one.
type NativeRouters struct {
	Nodes  map[string]bool
	Routes map[int]string // the node each route is served through, by line
	// Unserved is the routes nothing serves until another function, maybe in
	// another file, names what they are written in, by line.
	Unserved map[int]bool
	Mounts   []NativeMount
}

// KtorRouters reads the Route extension functions of a file and their calls.
func KtorRouters(src []byte) NativeRouters {
	out := NativeRouters{Nodes: map[string]bool{}, Routes: map[int]string{}, Unserved: map[int]bool{}}
	if !ktorImport.Match(src) {
		return out
	}
	v := newCodeView(string(src), scanKotlin)
	calls := v.allCalls()
	consts := readConsts(v)
	funs := ktorFuns(v)
	for _, f := range funs {
		out.Nodes[f.name] = true
	}
	scopes := ktorScopes(v, funs, consts)
	for i, c := range calls {
		if c.RecvStart != c.NameStart {
			continue
		}
		if !scopes[i].routing {
			continue
		}
		prefix, fun := scopes[i].prefix, scopes[i].fun
		if httpMethods[strings.ToUpper(c.Name)] {
			if fun != "" {
				out.Routes[v.line(c.NameStart)] = fun
				out.Unserved[v.line(c.NameStart)] = true
			}
			continue
		}
		if fun != "" && (c.Name == "handle" || c.Name == "webSocket" || c.Name == "webSocketRaw") {
			out.Routes[v.line(c.NameStart)] = fun
			out.Unserved[v.line(c.NameStart)] = true
			continue
		}
		if c.BlockOpen < 0 && c.Name != "route" {
			out.Mounts = append(out.Mounts, NativeMount{Parent: fun, Child: c.Name, Prefix: prefix, Line: v.line(c.NameStart)})
		}
	}
	return out
}

var (
	rustFn         = relazy.New(`\bfn\s+(\w+)\s*(?:<[^{(]*>)?\s*\(`)
	rustBinding    = relazy.New(`(?:\blet\s+(?:mut\s+)?|[;{}]\s*)(\w+)\s*(?::[^=;{}]+)?=\s*$`)
	rustUse        = relazy.New(`(?m)^\s*(?:pub(?:\([^)]*\))?\s+)?use\s+([^;]+);`)
	rustNamed      = relazy.New(`^(\w+(?:\s*::\s*\w+)*)\s*(?:\(|$)`)
	rustRoutesMac  = relazy.New(`^(?:\w+::)?\w*routes!\s*\[([\s\S]*)\]$`)
	rustRoutesAt   = relazy.New(`\b(?:\w+::)?\w*routes!\s*\[`)
	rustRoutesHead = relazy.New(`^(?:\w+::)?\w*routes!\s*\[`)
	rustURIMac     = relazy.New(`^(?:rocket::)?uri!\s*\(\s*("[^"]*")\s*\)$`)
	rustReturns    = relazy.New(`^(?:return\s+)?(?:(?:Ok|Some)\s*\(\s*)?`)
)

type rustFnSpan struct {
	name       string
	start, end int
}

// RustRouters reads the routers a Rust file builds and what they are served
// under.
func RustRouters(src []byte) NativeRouters {
	out := NativeRouters{Nodes: map[string]bool{}, Routes: map[int]string{}, Unserved: map[int]bool{}}
	text := string(src)
	lines := strings.Split(text, "\n")
	v := newCodeView(text, scanRust)
	calls := v.allCalls()
	consts := readConsts(v)

	var fns []rustFnSpan
	for _, m := range rustFn.FindAllStringSubmatchIndex(v.code, -1) {
		params, ok := v.pair[m[1]-1]
		if !ok {
			continue
		}
		open := bodyOpen(v.code, params, "{;")
		if open < 0 || v.code[open] == ';' {
			continue
		}
		if end, ok := v.pair[open]; ok {
			name := v.code[m[2]:m[3]]
			fns = append(fns, rustFnSpan{name, open, end})
			out.Nodes[name] = true
		}
	}
	spans := make([]scanArg, len(fns))
	for i, f := range fns {
		spans[i] = scanArg{f.start, f.end}
	}
	bodies := newNestedSpans(spans) // fns are in source order, so indexes agree
	fnAt := func(at int) string {
		if i := bodies.at(at); i >= 0 {
			return fns[i].name
		}
		return ""
	}
	// boundTo is the node an expression starting at an offset is part of.
	boundTo := func(at int) string {
		fn := fnAt(at)
		from := max(at-300, 0)
		if m := rustBinding.FindStringSubmatch(v.code[from:at]); m != nil {
			return fn + "/" + m[1]
		}
		return fn
	}
	// owners is that of the outermost expression each call is written in. The
	// call holding another comes before it, so its owner is known.
	first := v.firsts()
	owners := make([]string, len(calls))
	for i, c := range calls {
		if first[i] != i {
			owners[i] = owners[first[i]]
			continue
		}
		node := boundTo(c.RecvStart)
		if strings.Contains(node, "/") {
			out.Nodes[node] = true
		} else if c.Parent >= 0 && c.Parent < i {
			node = owners[c.Parent]
		}
		owners[i] = node
	}
	prefixes := rustBuilderPrefixes(v, consts)

	for _, r := range extractRust(lines) {
		if r.Handler != "" {
			out.Routes[r.Line] = r.Handler // an attribute's: served by what names the function
			if r.Framework == FrameworkRustRocket {
				out.Unserved[r.Line] = true
			}
		}
	}
	for i, c := range calls {
		if (c.Name == "route" || c.Name == "to" && calls[first[i]].Name == "resource") && c.RecvStart < c.NameStart {
			out.Routes[v.line(c.NameStart)] = owners[i]
		}
	}

	// Unit tests share the file and mount its routers in applications of
	// their own.
	limit := len(text)
	if at := strings.Index(v.code, "#[cfg(test)]"); at >= 0 {
		limit = at
	}
	uses := rustUses(v.code)
	add := func(at int, parent, expr, prefix string) {
		m := rustNamed.FindStringSubmatch(strings.TrimSpace(expr))
		if m == nil {
			return
		}
		segs := strings.Split(strings.Join(strings.Fields(m[1]), ""), "::")
		mount := NativeMount{Parent: parent, Prefix: prefix, Line: v.line(at)}
		if len(segs) == 1 {
			if local := fnAt(at) + "/" + segs[0]; out.Nodes[local] {
				mount.Child = local
				out.Mounts = append(out.Mounts, mount)
				return
			}
			if out.Nodes[segs[0]] {
				mount.Child = segs[0]
				out.Mounts = append(out.Mounts, mount)
				return
			}
		}
		if full, ok := uses[segs[0]]; ok {
			segs = append(append([]string{}, full...), segs[1:]...)
		}
		for len(segs) > 1 && (segs[0] == "crate" || segs[0] == "self" || segs[0] == "super") {
			segs = segs[1:]
		}
		if segs[0] == "actix_web" || segs[0] == "axum" || segs[0] == "rocket" || len(segs) == 2 && segs[0] == "web" {
			return // the framework's own web::scope(), not a function of the project
		}
		mount.Child = segs[len(segs)-1]
		mount.Module = strings.Join(segs[:len(segs)-1], "/")
		out.Mounts = append(out.Mounts, mount)
	}
	inMount := map[int]bool{} // where a routes![] that is mounted in place starts
	for i, c := range calls {
		if c.NameStart >= limit || c.RecvStart >= c.NameStart {
			continue
		}
		prefix, args := "", c.Args
		switch {
		case (c.Name == "nest" || c.Name == "mount") && len(args) == 2:
			expr := v.arg(args[0])
			if m := rustURIMac.FindStringSubmatch(strings.TrimSpace(expr)); m != nil {
				expr = m[1]
			}
			prefix, args = consts.path(expr).val, args[1:]
		case (c.Name == "merge" || c.Name == "service" || c.Name == "configure") && len(args) == 1:
		default:
			continue
		}
		prefix = joinRoutePath(prefixes[i], prefix)
		expr := strings.TrimSpace(v.arg(args[0]))
		// The prefix is looked at first: an argument may hold the rest of the file.
		if rustRoutesHead.MatchString(expr[:min(len(expr), 200)]) {
			m := rustRoutesMac.FindStringSubmatch(expr)
			if m == nil {
				continue
			}
			inMount[args[0].Start] = true
			for _, h := range splitTopLevelArgs(m[1] + ")") {
				add(c.NameStart, owners[i], h, prefix)
			}
			continue
		}
		if c.Name != "mount" || strings.HasSuffix(expr, ")") {
			// `api.clone()`, `users::router().with_state(s)`: what is mounted
			// is what the chain starts from.
			if m := pathHead.FindString(expr); m != "" {
				add(c.NameStart, owners[i], m, prefix)
			}
		}
	}
	// `fn routes() -> Vec<Route> { routes![show, make] }`: the function that is
	// mounted serves them.
	for _, m := range rustRoutesAt.FindAllStringIndex(v.code[:limit], -1) {
		fn := fnAt(m[0])
		if end, ok := v.pair[m[1]-1]; ok && fn != "" && !inMount[m[0]] {
			for _, h := range splitTopLevelArgs(v.text(m[1], end) + ")") {
				add(m[0], fn, h, "")
			}
		}
	}
	// A router handed on without a mount: `let app = api.layer(x);` and the
	// function's result, `api` or `Ok(api)`.
	for i, c := range calls {
		if first[i] == i && c.NameStart < limit && c.RecvStart < c.NameStart {
			root := v.recv(c)
			if local := fnAt(c.NameStart) + "/" + root; root != "" && out.Nodes[local] {
				if to := owners[i]; to != local && strings.Contains(to, "/") {
					out.Mounts = append(out.Mounts, NativeMount{Parent: to, Child: local, Line: v.line(c.NameStart)})
				}
			}
		}
	}
	for _, f := range fns {
		if f.start >= limit {
			continue
		}
		tail := rustTail(v, f)
		tail = tail[len(rustReturns.FindString(tail)):]
		if m := pathHead.FindString(tail); m != "" && !strings.Contains(m, "::") && out.Nodes[f.name+"/"+m] {
			out.Mounts = append(out.Mounts, NativeMount{Parent: f.name, Child: f.name + "/" + m, Line: v.line(f.end)})
		} else if m != "" && strings.HasPrefix(strings.TrimSpace(tail[len(m):]), "(") {
			add(f.end-1, f.name, m, "") // the result of another function
		}
	}
	return out
}

var pathHead = relazy.New(`^\w+(?:\s*::\s*\w+)*`)

// rustTail is a function body's last expression.
func rustTail(v *codeView, f rustFnSpan) string {
	from := f.start + 1
	last := len(strings.TrimRight(v.code[:f.end], " \t\r\n"))
	for i := from; i < f.end; i++ {
		switch v.code[i] {
		case '(', '[', '{':
			if end, ok := v.pair[i]; ok {
				if v.code[i] == '{' {
					from = end + 1
				}
				i = end
			}
		case ';':
			if i+1 < last {
				from = i + 1
			}
		}
	}
	if from >= f.end {
		return ""
	}
	return strings.TrimSpace(v.code[from:f.end])
}

// rustUses is the full path of each name a file's use declarations bring in.
func rustUses(code string) map[string][]string {
	out := map[string][]string{}
	for _, m := range rustUse.FindAllStringSubmatch(code, -1) {
		rustUseTree(m[1], out)
	}
	return out
}

// maxUseSegments is the longest module path read from a use declaration.
const maxUseSegments = 64

// rustUseTree reads one use tree, `a::{b, c::{self, d as e}}`, in a single
// pass. A tree nested or named deeper than any written by hand is left at that
// point.
func rustUseTree(tree string, out map[string][]string) {
	segments := func(prefix []string, s string) []string {
		segs := prefix[:len(prefix):len(prefix)]
		for _, seg := range strings.SplitN(s, "::", maxUseSegments+2) {
			if seg = strings.TrimSpace(seg); seg != "" {
				segs = append(segs, seg)
			}
		}
		return segs
	}
	leaf := func(prefix []string, s string) bool {
		p, alias, renamed := strings.Cut(strings.TrimSpace(s), " as ")
		segs := segments(prefix, p)
		if len(segs) == len(prefix) {
			return true
		}
		if len(segs) > maxUseSegments {
			return false
		}
		if n := len(segs); n > 1 && segs[n-1] == "self" {
			segs = segs[:n-1]
		}
		name := segs[len(segs)-1]
		if renamed {
			name = strings.TrimSpace(alias)
		}
		if len(segs) > 1 && name != "*" {
			out[name] = segs
		}
		return true
	}
	var outer [][]string
	var prefix []string
	start := 0
	for i := 0; i < len(tree); i++ {
		switch tree[i] {
		case '{':
			outer = append(outer, prefix)
			prefix = segments(prefix, tree[start:i])
			if len(outer) > maxPathDepth || len(prefix) > maxUseSegments {
				return
			}
			start = i + 1
		case ',', '}':
			if !leaf(prefix, tree[start:i]) {
				return
			}
			start = i + 1
			if tree[i] == '}' {
				if len(outer) == 0 {
					return
				}
				prefix, outer = outer[len(outer)-1], outer[:len(outer)-1]
			}
		}
	}
	leaf(prefix, tree[start:])
}
