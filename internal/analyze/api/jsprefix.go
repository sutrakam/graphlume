package api

import (
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Prefixes a JS/TS router carries other than from app.use('/x', router): its
// own (`new Router({ prefix })`, `new Hono().basePath('/x')`), and the one a
// Fastify plugin is registered under.

var (
	// jsPrefixName is a first argument of use() that names a path and not a
	// middleware: BASE, API_PREFIX, config.apiPrefix, paths.users. Middleware
	// is named in camel case after what it does.
	jsPrefixName = relazy.New(`(?:^|\.)[A-Z][A-Z0-9_]*$|(?i:prefix|path|route|base|url|endpoint|mount)\w*$|(?:^|\.)(?:api|v\d+)$|[a-z\d](?:Root|Version|Namespace)$|(?i:^|\.)(?:paths|routes|urls|endpoints)\.\w+$`)
	// jsStringMade is an expression that can only be a string or a list of
	// them: a template, a concatenation with a literal, an array.
	jsStringMade = relazy.New("^[`\\[]|^['\"][^'\"]*['\"]\\s*\\+|\\+\\s*['\"`]")
	jsCallName   = relazy.New(`^([\w$.]+)\s*\(`)
	jsFuncDecl   = relazy.New(`\bfunction\s+([A-Za-z_$][\w$]*)\s*\(`)
	jsObjConst   = relazy.New(`\b(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*(?::[^=]+)?=\s*\{`)
	jsFuncConst  = relazy.New(`\b(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*(?::[^=]+)?=\s*(?:async\s*)?(?:function\b[^(]*)?\(`)
)

// jsMountPrefix reads the first of several arguments of use(). isPrefix is
// false for a middleware. A name says which it is by its value when the file
// declares it, and by how it is spelled when it does not; one that is spelled
// like neither is taken for the middleware it nearly always is.
func jsMountPrefix(expr string, consts *constSet) (p readPath, isPrefix bool) {
	p = consts.path(expr)
	if consts.text[expr] {
		return p, true // a variable holding a string: no middleware
	}
	if len(expr) > maxPathExpr {
		return p, false
	}
	if p.full || jsStringMade.MatchString(expr) {
		return p, true
	}
	name := expr
	if m := jsCallName.FindStringSubmatch(expr); m != nil {
		name = m[1]
	} else if !jsIdentPath.MatchString(expr) {
		return p, false
	}
	return p, jsPrefixName.MatchString(name)
}

// jsObjectValue is the value of a key of an object literal argument; ok is
// false when the argument is no object literal or has no such key. A
// shorthand `{ prefix }` is the name itself.
func jsObjectValue(v *codeView, a scanArg, key string) (string, bool) {
	if a.End-a.Start < 2 || v.code[a.Start] != '{' {
		return "", false
	}
	if val, ok := jsObjectArg(v, a, key); ok {
		return v.arg(val), true
	}
	return "", false
}

// jsObjectArg is where that value is written.
func jsObjectArg(v *codeView, a scanArg, key string) (scanArg, bool) {
	if a.End-a.Start < 2 || v.code[a.Start] != '{' {
		return scanArg{}, false
	}
	for _, kv := range v.splitArgs(a.Start+1, a.End-1) {
		text := v.arg(kv)
		if strings.TrimSpace(text) == key {
			return kv, true
		}
		k, val, ok := strings.Cut(text, ":")
		if ok && strings.Trim(strings.TrimSpace(k), `'"`) == key {
			return scanArg{kv.End - len(strings.TrimLeft(val, " \t\r\n")), kv.End}, true
		}
	}
	return scanArg{}, false
}

// jsAssignedTo is the variable an expression starting at an offset is
// assigned to, "" when it is not the whole start of a declaration.
func jsAssignedTo(v *codeView, at int) string {
	from := at - 400
	if from < 0 {
		from = 0
	}
	if m := jsAssignHead.FindStringSubmatch(v.text(from, at)); m != nil {
		return m[1]
	}
	return ""
}

// jsOwnPrefixes reads the prefix each router of a file gives itself, and the
// routers made from another one by basePath, as mounts on it. Only Koa's and
// Hono's routers have either; fw says which packages the file imports.
func jsOwnPrefixes(v *codeView, consts *constSet, koa, hono bool) (own map[string]string, derived []JSMount) {
	own = map[string]string{}
	calls := v.allCalls()
	first := v.firsts()
	for i, c := range calls {
		switch {
		case koa && c.New && len(c.Args) > 0:
			if expr, ok := jsObjectValue(v, c.Args[0], "prefix"); ok {
				if name := jsAssignedTo(v, c.RecvStart); name != "" {
					own[name] = consts.path(expr).val
				}
			}
		case koa && c.Name == "prefix" && len(c.Args) == 1 && c.RecvStart < c.NameStart:
			if recv := v.recv(c); jsIdentPath.MatchString(recv) {
				own[lastIdent(recv)] = consts.path(v.arg(c.Args[0])).val
			}
		case hono && c.Name == "basePath" && len(c.Args) == 1 && c.RecvStart < c.NameStart:
			name := jsAssignedTo(v, c.RecvStart)
			if name == "" {
				continue
			}
			prefix := consts.path(v.arg(c.Args[0])).val
			if root := v.recv(calls[first[i]]); root != "" {
				if jsIdentPath.MatchString(root) {
					derived = append(derived, JSMount{Parent: root, Child: name, Prefix: prefix, Line: v.line(c.NameStart)})
				}
				continue
			}
			if calls[first[i]].Name == "Hono" {
				own[name] = prefix
			}
		}
	}
	return own, derived
}

// jsPluginScope is the body of a function registered as a Fastify plugin: the
// routes written in it are served under the prefix of the registration.
type jsPluginScope struct {
	start, end int
	at         int // where register() is called
	prefix     string
}

// jsPluginScopes is the plugin functions of a file, each with the prefix its
// registrations give it.
type jsPluginScopes struct {
	bodies   nestedSpans
	prefixes []string
}

// jsPlugins reads the `x.register(plugin, { prefix })` calls of a file: those
// whose plugin is a function of the file as scopes, those whose plugin is
// another module's as mounts.
func jsPlugins(v *codeView, consts *constSet, imports map[string]JSImport) (*jsPluginScopes, []JSMount) {
	if !strings.Contains(v.code, "register") {
		return nil, nil
	}
	var found []jsPluginScope
	var mounts []JSMount
	var bodies map[string]scanArg
	for _, c := range v.allCalls() {
		if c.Name != "register" || c.RecvStart >= c.NameStart || len(c.Args) == 0 {
			continue
		}
		prefix, plugin := "", c.Args[0]
		for _, a := range c.Args[:min(len(c.Args), 2)] {
			expr, ok := jsObjectValue(v, a, "prefix")
			if routes, nested := jsObjectArg(v, a, "routes"); nested {
				expr, ok = jsObjectValue(v, routes, "prefix") // hapi's { routes: { prefix } }
			}
			if ok {
				prefix = consts.path(expr).val
			}
		}
		if p, ok := jsObjectArg(v, plugin, "plugin"); ok {
			plugin = p // hapi's { plugin, options, routes }
		}
		if v.funcLiteral(plugin) {
			found = append(found, jsPluginScope{plugin.Start, plugin.End, c.NameStart, prefix})
			continue
		}
		name := strings.TrimSpace(v.arg(plugin))
		m := JSMount{Parent: strings.TrimPrefix(v.recv(c), "this."), Prefix: prefix, Line: v.line(c.NameStart), Plugin: true, at: c.NameStart}
		if r := jsInlineRequire.FindStringSubmatch(name); r != nil {
			m.ChildModule = r[1]
			mounts = append(mounts, m)
			continue
		}
		if !jsIdentPath.MatchString(name) {
			continue
		}
		if bodies == nil {
			bodies = jsFunctionBodies(v)
		}
		if b, ok := bodies[name]; ok {
			found = append(found, jsPluginScope{b.Start, b.End, c.NameStart, prefix})
			continue
		}
		if head, _, _ := strings.Cut(name, "."); imports[head].Module != "" {
			m.Child = name
			mounts = append(mounts, m)
		}
	}
	scopes := newJSPluginScopes(found)
	for i := range mounts {
		mounts[i].Prefix = joinRoutePath(scopes.prefix(mounts[i].at), mounts[i].Prefix)
	}
	return scopes, mounts
}

// jsFunctionBodies is where each named function of a file is written, from
// its parameters to the end of its body.
func jsFunctionBodies(v *codeView) map[string]scanArg {
	out := map[string]scanArg{}
	v.build()
	for _, re := range []*relazy.Regexp{jsFuncDecl, jsFuncConst} {
		for _, m := range re.FindAllStringSubmatchIndex(v.code, -1) {
			params, ok := v.pair[m[1]-1]
			if !ok {
				continue
			}
			open := bodyOpen(v.code, params, "{;")
			if open < 0 || v.code[open] == ';' {
				continue
			}
			if end, ok := v.pair[open]; ok {
				out[v.code[m[2]:m[3]]] = scanArg{m[1] - 1, end + 1}
			}
		}
	}
	// hapi's plugin is an object with a register method.
	for _, m := range jsObjConst.FindAllStringSubmatchIndex(v.code, -1) {
		if end, ok := v.pair[m[1]-1]; ok && strings.Contains(v.code[m[1]:end], "register") {
			out[v.code[m[2]:m[3]]] = scanArg{m[1] - 1, end + 1}
		}
	}
	return out
}

// newJSPluginScopes composes the prefix of each function once. A function
// registered under two prefixes serves its routes at both, and one route
// cannot say so; one registered from its own body has no single prefix either.
// That part is not known.
func newJSPluginScopes(found []jsPluginScope) *jsPluginScopes {
	at := map[int][]jsPluginScope{}
	var spans []scanArg
	for _, f := range found {
		if at[f.start] == nil {
			spans = append(spans, scanArg{f.start, f.end})
		}
		at[f.start] = append(at[f.start], f)
	}
	s := &jsPluginScopes{bodies: newNestedSpans(spans), prefixes: make([]string, len(spans))}
	const (
		unseen = iota
		busy
		done
	)
	state := make([]int, len(spans))
	var read func(i int) string
	read = func(i int) string {
		switch state[i] {
		case busy:
			return "/" + UnreadPart
		case done:
			return s.prefixes[i]
		}
		state[i] = busy
		got := ""
		for k, reg := range at[s.bodies.spans[i].Start] {
			full := reg.prefix
			if in := s.bodies.at(reg.at); in >= 0 {
				full = joinRoutePath(read(in), full)
			} else {
				full = joinRoutePath("", full)
			}
			if k > 0 && full != got {
				got = "/" + UnreadPart
				break
			}
			got = full
		}
		s.prefixes[i], state[i] = got, done
		return got
	}
	for i := range spans {
		read(i)
	}
	return s
}

// prefix is what the plugins holding an offset are registered under, outermost
// first.
func (s *jsPluginScopes) prefix(at int) string {
	if s == nil {
		return ""
	}
	if i := s.bodies.at(at); i >= 0 {
		return s.prefixes[i]
	}
	return ""
}

// jsInFilePrefixes composes each router's prefix from the mounts of its own
// file, in whatever order they are written: a parent is often mounted after
// its children are mounted on it. parents is the router each one is mounted on.
func jsInFilePrefixes(mounts []JSMount, own map[string]string) (prefixes, parents map[string]string) {
	prefixes, parents = map[string]string{}, map[string]string{}
	on := map[string]JSMount{}
	for _, m := range mounts {
		if m.Child != "" && !m.Plugin && !strings.Contains(m.Child, ".") && m.Child != m.Parent {
			on[m.Child] = m
			parents[m.Child] = m.Parent
		}
	}
	busy := map[string]bool{}
	var full func(name string) string
	full = func(name string) string {
		if p, ok := prefixes[name]; ok {
			return p
		}
		p := ""
		if m, ok := on[name]; ok {
			if busy[m.Parent] {
				p = "/" + UnreadPart // routers mounted on one another
			} else {
				busy[name] = true
				p = joinRoutePath(full(m.Parent), m.Prefix)
				delete(busy, name)
			}
		}
		if own[name] != "" {
			p = joinRoutePath(p, own[name])
		}
		prefixes[name] = p
		return p
	}
	names := make([]string, 0, len(on)+len(own))
	for name := range on {
		names = append(names, name)
	}
	for name := range own {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		full(name)
	}
	return prefixes, parents
}

// MountRoot follows a router to the one it is mounted on in the same file,
// until mounted says that one is served from another file.
func (r JSRouters) MountRoot(name string, mounted func(string) bool) string {
	for i := 0; i < 32; i++ {
		if mounted(name) {
			return name
		}
		up, ok := r.Parents[name]
		if !ok {
			return ""
		}
		name = up
	}
	return ""
}

// ResolvePrefix evaluates a mount's prefix again with the constants other
// modules export: value gives the value of an imported name.
func (r JSRouters) ResolvePrefix(m JSMount, value func(JSImport, string) (string, bool)) string {
	if m.Expr == "" {
		return m.Prefix
	}
	return evalPath(m.Expr, scanJS, func(name string) (string, bool) {
		if v, ok := r.Consts[name]; ok {
			return v, true
		}
		head, rest, _ := strings.Cut(name, ".")
		imp, ok := r.Imports[head]
		if !ok {
			return "", false
		}
		return value(imp, rest)
	}).val
}

// ExportedConst is the string an export of the module holds: the constant
// itself, or an entry of an exported object.
func (r JSRouters) ExportedConst(imp JSImport, member string) (string, bool) {
	name := imp.Name
	if name == "" {
		// The whole module or its default export: `paths.API`.
		if v, ok := r.Consts[defaultObject+"."+member]; ok {
			return v, true
		}
		if name = r.Default; name == "" {
			name, member = member, ""
		}
	}
	if local := r.RouterFor(name); local != "" {
		name = local
	}
	if member != "" {
		name += "." + member
	}
	if v, ok := r.Consts[name]; ok {
		return v, true
	}
	v, ok := r.Consts[defaultObject+"."+name] // module.exports = { paths: { ... } }
	return v, ok
}
