package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// defaultRouter names the router a module exports without binding it to a
// variable: `export default Router().use('/api', api)`.
const defaultRouter = "<default>"

var (
	// The statement head a router chain is assigned to: `const api =`,
	// `export default`, `module.exports =`.
	jsAssignHead  = relazy.New(`(?:^|[;{}\n])\s*(?:export\s+)?(?:const|let|var)\s+([a-zA-Z_$][\w$]*)\s*(?::\s*[\w$.<>\[\], ]+)?=\s*(?:new\s+)?$`)
	jsDefaultHead = relazy.New(`(?:^|[;{}\n])\s*(?:export\s+default|module\.exports\s*=)\s*(?:new\s+)?$`)
	// `module.exports = router.routes()`, koa-router's middleware for the
	// router: the module exports that router.
	jsExportRoutes = relazy.New(`^(?:module\.exports\s*=|export\s+default)\s*([a-zA-Z_$][\w$]*)\s*\.\s*(?:routes|middleware)\s*\(\s*\)\s*;?$`)
)

// jsUseMounts reads every `x.use(...)` call that mounts a router, as call
// expressions: a call the formatter wrapped, one chained on a router made in
// place (`Router().use(a).use(b)`), and the one-argument form that mounts a
// router at its parent's own path (`app.use(routes)`, koa's
// `api.use(users)` and `app.use(routes.routes())`). It also reports the
// variable the module exports as its default when that is a router made in
// place.
//
// Hono mounts with `app.route('/x', sub)`, which Express's one-argument
// route('/x') is not; it is read only in a file that imports Hono.
func jsUseMounts(v *codeView, consts *constSet, hono bool) (mounts []JSMount, defaultIsChain bool) {
	if !strings.Contains(v.src, "use") && !hono {
		return nil, false
	}
	koaMount := koaMountImport.MatchString(v.src)
	calls := v.allCalls()
	firsts := v.firsts()
	for i, c := range calls {
		if c.Name != "use" && (!hono || c.Name != "route" || len(c.Args) != 2) || c.RecvStart >= c.NameStart || len(c.Args) == 0 {
			continue
		}
		parent := jsChainOwner(v, calls[firsts[i]])
		if parent == "" {
			continue
		}
		if parent == defaultRouter {
			defaultIsChain = true
		}
		args := make([]string, len(c.Args))
		for k, a := range c.Args {
			args[k] = strings.TrimSpace(v.arg(a))
		}
		// koa-mount: app.use(mount('/x', users.routes())).
		if len(args) == 1 && koaMount && strings.HasPrefix(args[0], "mount(") {
			if args = splitTopLevelArgs(args[0][len("mount("):]); len(args) == 0 {
				continue
			}
		}
		// koa-router's allowedMethods() answers OPTIONS for the router mounted
		// beside it; it is not what is mounted.
		for len(args) > 1 && strings.HasSuffix(args[len(args)-1], ".allowedMethods()") {
			args = args[:len(args)-1]
		}
		m := JSMount{Parent: parent, Line: v.line(c.NameStart)}
		rest := args
		if q := jsQuoted.FindStringSubmatch(args[0]); q != nil {
			if len(args) < 2 {
				continue
			}
			m.Prefix, rest = q[1], args[1:]
		} else if len(args) > 1 {
			// use(PREFIX, router), or use(middleware, router). A prefix that
			// is not known here is kept as unread: dropping the mount left the
			// router's routes at "/", a path the application does not serve.
			p, isPrefix := jsMountPrefix(args[0], consts)
			if !isPrefix {
				p = readPath{full: true} // middleware: the router keeps its parent's path
			}
			m.Prefix, rest = p.val, args[1:]
			if !p.full {
				m.Expr = args[0]
			}
		}
		last := strings.TrimSpace(rest[len(rest)-1])
		if r := jsInlineRequire.FindStringSubmatch(last); r != nil {
			m.ChildModule = r[1]
			mounts = append(mounts, m)
			continue
		}
		// koa-router: api.routes() is the router api's middleware.
		for _, suf := range []string{".routes()", ".middleware()"} {
			last = strings.TrimSpace(strings.TrimSuffix(last, suf))
		}
		if !jsIdentPath.MatchString(last) {
			continue // an inline handler, express.static(...), cors()
		}
		m.Child = last
		mounts = append(mounts, m)
	}
	return mounts, defaultIsChain
}

// jsChainOwner names the router a use() call is made on: the identifier the
// chain starts from (`app`, `api`), or, for a router made in place
// (`Router().use(...)`, `new Router().use(...)`), the variable the chain is
// assigned to, or defaultRouter when the module exports it.
func jsChainOwner(v *codeView, first scanCall) string {
	root := v.recv(first)
	if root != "" && !jsServerInit.MatchString(strings.TrimSpace(v.text(first.RecvStart, first.Open))+"(") {
		root = strings.TrimPrefix(root, "this.")
		if jsIdentPath.MatchString(root) && !strings.Contains(root, ".") {
			return root
		}
		return ""
	}
	if !jsServerInit.MatchString(strings.TrimSpace(v.text(first.RecvStart, first.Open))+"(") &&
		!strings.HasSuffix(v.text(first.RecvStart, first.NameStart), "express.") {
		return ""
	}
	return jsMadeRouter(v, first)
}

// jsMadeRouter names a router made in place, by the call that makes it: the
// variable it is assigned to, defaultRouter when the module exports it, ""
// when neither.
func jsMadeRouter(v *codeView, first scanCall) string {
	head := v.text(first.RecvStart-400, first.RecvStart)
	if k := strings.LastIndexAny(head, ";}\n"); k >= 0 && k < len(head)-200 {
		head = head[k:]
	}
	if m := jsAssignHead.FindStringSubmatch(head); m != nil {
		return m[1]
	}
	if jsDefaultHead.MatchString(head) {
		return defaultRouter
	}
	return ""
}
