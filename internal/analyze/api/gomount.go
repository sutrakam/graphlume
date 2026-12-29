package api

import (
	"path"
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Go routers built in one function and filled in another.
//
// A Go service rarely declares its routes where their prefix is chosen. Gin:
//
//	api := r.Group("/api")
//	users.RegisterRoutes(api.Group("/users"))   // main.go
//	func RegisterRoutes(rg *gin.RouterGroup) {   // users/routes.go
//	    rg.GET("/:id", get)                      // served at /api/users/:id
//
// chi mounts a router another package builds and returns, and nests routes
// in closures that shadow the outer router's name:
//
//	r.Mount("/users", users.Routes())
//	r.Route("/admin", func(r chi.Router) { r.Get("/stats", stats) })
//
// Extract sees one file at a time, so those routes were "GET /:id" and
// "GET /stats". What a file says about its routers is read here: which
// function takes a router or returns one, which router variable each route
// is registered on and what prefix that variable carries inside its
// function, and the calls that hand a router to another function. A pass
// over the whole run joins them, as it does for FastAPI, Flask and Express.

// GoRouterFile is what one Go file says about its routers.
type GoRouterFile struct {
	Package string
	// Imports maps the name a file uses for a package to its import path.
	Imports map[string]string
	Funcs   map[string]*GoRouterFunc
	// Routes maps a route registration's line (1-based, as Route.Line) to the
	// function it is in and the router it is registered on.
	Routes map[int]GoRouteSite
}

// GoRouterFunc is one top-level function or method.
type GoRouterFunc struct {
	Name string
	// Recv is a method's receiver type without the pointer ("" for a
	// function). Methods are keyed Recv+"."+Name in GoRouterFile.Funcs:
	// several handler types in one package each have a Mount.
	Recv string
	// Param is the parameter that receives a router, "" when none does.
	Param string
	// Returns is the local router variable the function returns, "" when it
	// returns none.
	Returns string
	// Calls are the places this function hands a router to another one.
	Calls []GoRouterCall
}

// GoRouterVar is a router expression reduced to the router it was derived
// from (Root: a parameter or a local router) and the prefix added on the way.
type GoRouterVar struct {
	Root   string
	Prefix string
	// Chain names the groups the expression was derived through after Root,
	// outermost first, joined with "/": "v1" for `v1 := r.Group("/api")`,
	// "v1/admin" for `admin := v1.Group("/admin")`, and a closure's router
	// by its parameter and line ("r@12"). Middleware a group is given runs
	// for the routes of that group and of groups derived from it, not for
	// every route whose path happens to start with its prefix: gin's
	// `testAuth := r.Group("/api/ping")` is not under `v1 := r.Group("/api")`,
	// and v1.Use(auth) does not run for it.
	Chain string
}

// derive is the chain of a group named name made from v.
func (v GoRouterVar) derive(name string) string {
	if v.Chain == "" {
		return name
	}
	return v.Chain + "/" + name
}

// Under reports whether middleware attached to on runs for a route
// registered on v: the same root, a prefix of v's, and v derived from on.
func (on GoRouterVar) Under(v GoRouterVar) bool {
	if on.Root != v.Root {
		return false
	}
	a, b := strings.TrimSuffix(on.Prefix, "/"), strings.TrimSuffix(v.Prefix, "/")
	if a != "" && a != b && !strings.HasPrefix(b, a+"/") {
		return false
	}
	return on.Chain == "" || on.Chain == v.Chain || strings.HasPrefix(v.Chain, on.Chain+"/")
}

// GoRouteSite is where a route is registered.
type GoRouteSite struct {
	Func string
	Var  GoRouterVar
}

// GoRouterCall hands a router to a function: `pkg.Register(api)`,
// `r.Route("/x", pkg.Routes)`, or mounts what a function returns:
// `r.Mount("/x", pkg.Routes())`.
type GoRouterCall struct {
	// Qual is the name before the function's: a package (users.Register),
	// a value (h.Register), or the last field of a chain
	// (deps.MerchantAck.Mount gives "MerchantAck"). "" for a call in the
	// same package.
	Qual string
	// Made is the package whose constructor made the value the method is
	// called on: "orders" for `orders.New(db).Register(api)`.
	Made string
	Func string
	// Mounted is true for Mount: the callee RETURNS the router it fills.
	Mounted bool
	// Arg is the router the callee's routes end up under.
	Arg  GoRouterVar
	Line int
}

var (
	goPackage        = relazy.New(`^package\s+(\w+)`)
	goImportOne      = relazy.New(`^import\s+(?:(\w+|\.|_)\s+)?"([^"]+)"`)
	goImportLine     = relazy.New(`^(?:(\w+|\.|_)\s+)?"([^"]+)"`)
	goRouterFuncDecl = relazy.New(`^func\s*(?:\(\s*\w*\s*\*?\s*(\w+)(?:\[[^\]]*\])?\s*\)\s*)?(\w+)\s*\(([^)]*)\)`)
	goRouterType     = relazy.New(`^\*?(?:gin\.(?:RouterGroup|Engine|IRouter|IRoutes)|chi\.(?:Router|Mux)|echo\.(?:Group|Echo)|fiber\.(?:Router|App)|mux\.Router|http\.ServeMux)\b`)
	goNewRouter      = relazy.New(`\b(\w+)\s*:?=\s*(?:gin\.(?:Default|New)|chi\.NewRouter|chi\.NewMux|echo\.New|fiber\.New|mux\.NewRouter|http\.NewServeMux)\s*\(`)
	// `h := orders.NewHandler(db)`: the package a value's type is from.
	goMadeBy = relazy.New(`^(\w+)(?:\s*,\s*\w+)?\s*:?=\s*&?(\w+)\s*\.\s*(?:New\w*\s*\(|[A-Z]\w*\s*\{)`)
	// `orders.New(db).Register(api)`.
	goMadePass  = relazy.New(`(?:^|[^\w.])(\w+)\s*\.\s*New\w*\s*\([^()]*\)\s*\.\s*(\w+)\s*\(\s*(\w+)(?:\s*\.\s*Group\s*\(((?:[^()]|\([^()]*\))*)\))?\s*\)`)
	goMadeMount = relazy.New(`^\s*(\w+)\s*\.\s*New\w*\s*\([^()]*\)\s*\.\s*(\w+)\s*\(\s*\)\s*\)`)
	// `mux.Handle("/users/", http.StripPrefix("/users", users.Routes()))`.
	goStripMount = relazy.New(`\b(\w+)\s*\.\s*Handle\s*\(\s*"[^"]*"\s*,\s*http\s*\.\s*StripPrefix\s*\(`)
	// A chain that ends in a registration: r.Group("/x").GET(...).
	goChainHead  = relazy.New(`(?:^|[^\w.])(\w+)\s*\.\s*(?:Group|Use|With)\s*\([^()]*(?:\([^()]*\)[^()]*)*\)\s*\.\s*(?:Get|Post|Put|Patch|Delete|GET|POST|PUT|PATCH|DELETE|Handle|HandleFunc|Any|All|Add|Match|Method|MethodFunc)\s*\(`)
	goLocalMount = relazy.New(`\b(\w+)\s*\.\s*Mount\s*\((.+),\s*(\w+)\s*\)\s*$`)
	goWrapperNew = relazy.New(`^(\w+)\s*:?=\s*\w+\s*\.\s*New\w*\s*\(\s*\)`)
	// The prefix is read from the text after each of these up to the next
	// top-level comma (goFirstArg): a literal, a constant, or a value that is
	// not known and must not be dropped in silence.
	goGroupVar  = relazy.New(`\b(\w+)\s*:?=\s*(\w+)\s*\.\s*Group\s*\(`)
	goSubrouter = relazy.New(`\b(\w+)\s*:?=\s*(\w+)\s*\.\s*PathPrefix\s*\(`)
	goSubTail   = relazy.New(`^\s*\)\s*\.\s*Subrouter\s*\(`)
	goClosure   = relazy.New(`\b(\w+)\s*\.\s*(?:Route|Group)\s*\(`)
	goFuncParam = relazy.New(`^\s*func\s*\(\s*(\w+)\s`)
	goMountCall = relazy.New(`\b(\w+)\s*\.\s*(Mount|Route)\s*\(`)
	goMounted   = relazy.New(`^\s*(?:&?(?:\w+\s*\.\s*)*(\w+)\s*(?:\{\s*\}\s*)?\.\s*)?(\w+)\s*(\(\s*\)\s*)?\)`)
	// The argument of the Group may itself hold one level of calls.
	goPassRouter = relazy.New(`(?:^|[^\w.])(?:(?:\w+\s*\.\s*)*(\w+)\s*\.\s*)?(\w+)\s*\(\s*(\w+)(?:\s*\.\s*Group\s*\(((?:[^()]|\([^()]*\))*)\))?\s*\)`)
	// A registration by any of the routers' own methods, for the receiver.
	goRegister    = relazy.New(`(?:^|[^\w.])(?:\w+\s*\.\s*)*(\w+)\s*\.\s*(?:Get|Post|Put|Patch|Delete|GET|POST|PUT|PATCH|DELETE|Handle|HandleFunc|Any|All|Add|Match|Method|MethodFunc)\s*\(`)
	goReturnIdent = relazy.New(`^return\s+(\w+)\s*$`)
	goStringLit   = relazy.New("\"(?:[^\"\\\\]|\\\\.)*\"|`[^`]*`|'(?:[^'\\\\]|\\\\.)*'")
)

// GoRouters reads one Go file's router functions, route sites and calls.
func GoRouters(src []byte) GoRouterFile {
	return walkGoRouterScopes(strings.Split(string(src), "\n"), nil)
}

// walkGoRouterScopes reads a file's routers as GoRouters does. hook, when set,
// is called for every line inside a function, after the line's router
// scopes are opened, with the function's key and the resolver of router
// names at that line (goguards.go reads middleware through it).
func walkGoRouterScopes(lines []string, hook func(i int, fn string, resolve func(string) (GoRouterVar, bool))) GoRouterFile {
	out := GoRouterFile{Imports: map[string]string{}, Funcs: map[string]*GoRouterFunc{}, Routes: map[int]GoRouteSite{}}

	inImports := false
	var fn *GoRouterFunc
	var vars map[string]GoRouterVar
	// Variables the function initialises from a constructor call of another
	// package (`r := router.New()`): an application's own wrapper around
	// echo.New or gin.Default. Such a variable is taken for a router once
	// it is grouped with a literal prefix, `r.Group("/api")`.
	var made map[string]bool
	var madeBy map[string]string
	var local map[string]goLocalSub
	var chained *GoRouteSite // the router of a chain the line before left open
	type scope struct {
		name  string
		v     GoRouterVar
		depth int
	}
	var closures []scope
	depth := 0

	// The file's constants, read once a prefix is not a literal.
	var consts *constSet
	prefixOf := func(expr string) string {
		if lit, ok := stringLiteral(expr, scanGo); ok {
			return lit
		}
		if consts == nil {
			consts = readConsts(newCodeView(strings.Join(lines, "\n"), scanGo))
		}
		return consts.path(expr).val
	}

	resolve := func(name string) (GoRouterVar, bool) {
		for i := len(closures) - 1; i >= 0; i-- {
			if closures[i].name == name {
				return closures[i].v, true
			}
		}
		if v, ok := vars[name]; ok {
			return v, true
		}
		if fn != nil && name == fn.Param && name != "" {
			return GoRouterVar{Root: name}, true
		}
		return GoRouterVar{Root: name}, false
	}

	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		if m := goPackage.FindStringSubmatch(line); m != nil {
			out.Package = m[1]
			continue
		}
		if line == "import (" {
			inImports = true
			continue
		}
		if inImports {
			if line == ")" {
				inImports = false
			} else if m := goImportLine.FindStringSubmatch(line); m != nil {
				out.Imports[importName(m[1], m[2])] = m[2]
			}
			continue
		}
		if m := goImportOne.FindStringSubmatch(line); m != nil {
			out.Imports[importName(m[1], m[2])] = m[2]
			continue
		}

		// A top-level declaration starts at column 0 and ends at a lone "}".
		if strings.HasPrefix(raw, "func") {
			if m := goRouterFuncDecl.FindStringSubmatch(line); m != nil {
				fn = &GoRouterFunc{Recv: m[1], Name: m[2], Param: routerParam(m[3])}
				out.Funcs[fn.Key()] = fn
				vars = map[string]GoRouterVar{}
				made = map[string]bool{}
				madeBy = map[string]string{}
				local = goLocalMounts(lines, i)
				closures = nil
				depth = 0
			}
		}
		if fn == nil {
			continue
		}

		// Scopes: a closure that receives a router opens one at the depth
		// the line starts at, and closes when the braces return to it. It is
		// opened before the line's routes are read, so a closure written on
		// one line puts its own routes under its prefix.
		// Each pattern is tried only on a line holding a literal it requires;
		// they ran on every line of every Go file and were most of the cost.
		hasQuote := strings.Contains(line, `"`)
		if strings.Contains(line, "func") && (strings.Contains(line, "Route") || strings.Contains(line, "Group")) {
			for _, m := range goClosure.FindAllStringSubmatchIndex(line, -1) {
				prefix, rest := "", line[m[1]:]
				if !goFuncParam.MatchString(rest) {
					expr, after, more := goFirstArg(rest)
					if !more {
						continue
					}
					prefix, rest = expr, after
				}
				fp := goFuncParam.FindStringSubmatch(rest)
				if fp == nil {
					continue
				}
				if parent, ok := resolve(line[m[2]:m[3]]); ok {
					if prefix != "" {
						prefix = prefixOf(prefix)
					}
					closures = append(closures, scope{name: fp[1],
						v: GoRouterVar{Root: parent.Root, Prefix: joinRoutePath(parent.Prefix, prefix),
							Chain: parent.derive(fp[1] + "@" + strconv.Itoa(i+1))}, depth: depth})
				}
				break
			}
		}
		if m := findIf(strings.Contains(line, "New") || strings.Contains(line, "Default"), goNewRouter, line); m != nil {
			vars[m[1]] = GoRouterVar{Root: m[1]}
			if sub, ok := local[m[1]]; ok {
				// r.Mount("/x", sub) further down serves it below r.
				parent, known := resolve(sub.parent)
				prefix := UnreadPart
				if sub.expr != "" && (known || sub.plain) {
					prefix = prefixOf(sub.expr)
				}
				vars[m[1]] = GoRouterVar{Root: parent.Root, Prefix: joinRoutePath(parent.Prefix, prefix), Chain: parent.derive(m[1])}
			}
		}
		if m := findIf(strings.Contains(line, "New"), goWrapperNew, line); m != nil {
			made[m[1]] = true
		}
		if m := findIf(strings.Contains(line, "."), goMadeBy, line); m != nil {
			madeBy[m[1]] = m[2]
		}
		if strings.Contains(line, "Group") {
			if m := goGroupVar.FindStringSubmatchIndex(line); m != nil {
				name, from := line[m[2]:m[3]], line[m[4]:m[5]]
				expr, _, _ := goFirstArg(line[m[1]:])
				if _, ok := resolve(from); !ok && made[from] && strings.HasPrefix(expr, `"`) {
					vars[from] = GoRouterVar{Root: from}
				}
				if parent, ok := resolve(from); ok && expr != "" {
					vars[name] = GoRouterVar{Root: parent.Root, Prefix: joinRoutePath(parent.Prefix, prefixOf(expr)), Chain: parent.derive(name)}
				}
			}
		}
		if strings.Contains(line, "Subrouter") {
			if m := goSubrouter.FindStringSubmatchIndex(line); m != nil {
				name := line[m[2]:m[3]]
				expr, after, _ := goFirstArg(line[m[1]:])
				if parent, ok := resolve(line[m[4]:m[5]]); ok && goSubTail.MatchString(after) {
					vars[name] = GoRouterVar{Root: parent.Root, Prefix: joinRoutePath(parent.Prefix, prefixOf(expr)), Chain: parent.derive(name)}
				}
			}
		}
		if hook != nil {
			hook(i, fn.Key(), resolve)
		}
		if stripped, _ := goStripWith(line); stripped != line {
			line = stripped
		}
		if m := findIf(hasQuote, goRouterVerb, line); m != nil {
			if v, ok := resolve(m[1]); ok {
				out.Routes[i+1] = GoRouteSite{Func: fn.Key(), Var: v}
			}
		}
		inScope := len(vars) > 0 || len(closures) > 0 || fn.Param != ""
		if _, seen := out.Routes[i+1]; !seen && inScope {
			for _, m := range goRegister.FindAllStringSubmatch(line, -1) {
				if v, ok := resolve(m[1]); ok {
					out.Routes[i+1] = GoRouteSite{Func: fn.Key(), Var: v}
					break
				}
			}
			if m := goChainHead.FindStringSubmatch(line); m != nil {
				if v, ok := resolve(m[1]); ok {
					out.Routes[i+1] = GoRouteSite{Func: fn.Key(), Var: v}
				}
			}
		}
		if _, seen := out.Routes[i+1]; !seen && chained != nil {
			out.Routes[i+1] = *chained
		}
		if site, ok := out.Routes[i+1]; ok && strings.HasSuffix(line, ".") {
			chained = &site
		} else {
			chained = nil
		}
		if c, ok := goMountOf(line, resolve, prefixOf); ok {
			c.Line = i + 1
			if c.Made == "" {
				c.Made = madeBy[c.Qual]
			}
			fn.Calls = append(fn.Calls, c)
		} else if inScope {
			for _, m := range goMadePass.FindAllStringSubmatch(line, -1) {
				v, ok := resolve(m[3])
				if _, isRouter := out.Imports[m[1]]; !ok || !isRouter {
					continue
				}
				group := ""
				if expr, _, _ := goFirstArg(m[4] + ")"); expr != "" {
					group = prefixOf(expr)
				}
				fn.Calls = append(fn.Calls, GoRouterCall{Made: m[1], Func: m[2],
					Arg: GoRouterVar{Root: v.Root, Prefix: joinRoutePath(v.Prefix, group), Chain: v.Chain}, Line: i + 1})
			}
			// A call passes a router on only if its argument resolves to one,
			// and nothing resolves while no router is in scope.
			for _, m := range goPassRouter.FindAllStringSubmatch(line, -1) {
				qual, callee, arg := m[1], m[2], m[3]
				if _, isRouter := resolve(qual); isRouter && qual != "" {
					continue // a method of the router itself: r.Use(mw)
				}
				// A function named like a router method (audit.Mount(g)) is
				// still a function: methods of a router are the qual check above.
				v, ok := resolve(arg)
				if !ok {
					continue
				}
				group := ""
				if expr, _, _ := goFirstArg(m[4] + ")"); expr != "" {
					group = prefixOf(expr)
				}
				fn.Calls = append(fn.Calls, GoRouterCall{Qual: qual, Func: callee, Made: madeBy[qual],
					Arg: GoRouterVar{Root: v.Root, Prefix: joinRoutePath(v.Prefix, group), Chain: v.Chain}, Line: i + 1})
			}
		}
		if m := goReturnIdent.FindStringSubmatch(line); m != nil {
			if v, ok := vars[m[1]]; ok && v.Root == m[1] {
				fn.Returns = m[1]
			}
		}

		depth += goBraceDelta(line)
		for len(closures) > 0 && depth <= closures[len(closures)-1].depth {
			closures = closures[:len(closures)-1]
		}
		if raw == "}" {
			fn, vars, closures, depth = nil, nil, nil, 0
		}
	}
	return out
}

// goMountOf reads `r.Mount("/x", pkg.Routes())` and `r.Route("/x", pkg.Routes)`.
func goMountOf(line string, resolve func(string) (GoRouterVar, bool), prefixOf func(string) string) (GoRouterCall, bool) {
	if m := findIf(strings.Contains(line, "StripPrefix"), goStripMount, line); m != nil {
		v, ok := resolve(m[1])
		expr, after, more := goFirstArg(line[strings.Index(line, m[0])+len(m[0]):])
		if t := goMounted.FindStringSubmatch(after); ok && more && t != nil && t[3] != "" {
			return GoRouterCall{Qual: t[1], Func: t[2], Mounted: true,
				Arg: GoRouterVar{Root: v.Root, Prefix: joinRoutePath(v.Prefix, prefixOf(expr)), Chain: v.Chain}}, true
		}
		return GoRouterCall{}, false
	}
	if !strings.Contains(line, "Mount") && !strings.Contains(line, "Route") {
		return GoRouterCall{}, false
	}
	for _, m := range goMountCall.FindAllStringSubmatchIndex(line, -1) {
		mounted := line[m[4]:m[5]] == "Mount"
		expr, after, more := goFirstArg(line[m[1]:])
		if !more {
			continue
		}
		t := goMounted.FindStringSubmatch(after)
		by := ""
		if m := goMadeMount.FindStringSubmatch(after); m != nil && mounted {
			t, by = []string{"", "", m[2], "()"}, m[1]
		}
		if t == nil || t[2] == "func" || mounted != (t[3] != "") {
			continue
		}
		v, ok := resolve(line[m[2]:m[3]])
		if !ok {
			continue
		}
		return GoRouterCall{Qual: t[1], Func: t[2], Made: by, Mounted: mounted,
			Arg: GoRouterVar{Root: v.Root, Prefix: joinRoutePath(v.Prefix, prefixOf(expr)), Chain: v.Chain}}, true
	}
	return GoRouterCall{}, false
}

// goLocalSub is where a function mounts a router it made itself.
type goLocalSub struct {
	parent, expr string // expr is "" when it is mounted twice
	plain        bool   // the parent is a router the function makes or is handed
}

// goLocalMounts reads the `r.Mount("/x", sub)` calls of the function starting
// on a line. They are written after the routes of sub are.
func goLocalMounts(lines []string, from int) map[string]goLocalSub {
	var out map[string]goLocalSub
	made := map[string]bool{}
	if m := goRouterFuncDecl.FindStringSubmatch(strings.TrimSpace(lines[from])); m != nil {
		made[routerParam(m[3])] = true
	}
	for i := from + 1; i < len(lines) && lines[i] != "}"; i++ {
		if strings.HasPrefix(lines[i], "func") {
			break // the function was written on one line: this is the next one
		}
		if strings.Contains(lines[i], "New") {
			if m := goNewRouter.FindStringSubmatch(lines[i]); m != nil {
				made[m[1]] = true
			}
		}
		if !strings.Contains(lines[i], "Mount") {
			continue
		}
		line := strings.TrimSpace(lines[i])
		m := goLocalMount.FindStringSubmatch(line)
		if m == nil || strings.HasPrefix(line, "//") {
			continue
		}
		if out == nil {
			out = map[string]goLocalSub{}
		}
		sub := goLocalSub{parent: m[1], expr: strings.TrimSpace(m[2])}
		if _, twice := out[m[3]]; twice {
			sub.expr = ""
		}
		out[m[3]] = sub
	}
	for name, sub := range out {
		sub.plain = made[sub.parent]
		out[name] = sub
	}
	return out
}

// goFirstArg is the first argument of the call whose "(" ends just before s,
// and the text after it: after the comma when more is true, from the closing
// parenthesis (or the end of the line) otherwise.
func goFirstArg(s string) (arg, rest string, more bool) {
	depth := 0
	var quote byte
	if len(s) > maxPathExpr {
		s = s[:maxPathExpr] // no path is that long: what is cut is unread
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			switch {
			case c == '\\' && quote != '`':
				i++
			case c == quote:
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '`', '\'':
			quote = c
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth == 0 {
				return strings.TrimSpace(s[:i]), s[i:], false
			}
			depth--
		case ',':
			if depth == 0 {
				return strings.TrimSpace(s[:i]), s[i+1:], true
			}
		}
	}
	return strings.TrimSpace(s), "", false
}

// Key is how GoRouterFile.Funcs and GoRouteSite.Func name the function:
// "Type.Method" for a method, the name for a function.
func (f *GoRouterFunc) Key() string {
	if f.Recv != "" {
		return f.Recv + "." + f.Name
	}
	return f.Name
}

// routerParam names the parameter of a parameter list whose type is a router.
func routerParam(params string) string {
	for _, p := range strings.Split(params, ",") {
		f := strings.Fields(strings.TrimSpace(p))
		if len(f) == 2 && goRouterType.MatchString(f[1]) {
			return f[0]
		}
	}
	return ""
}

// importName is the name a file refers to an import by: its alias, or the
// last element of the path (the one before a major-version suffix).
func importName(alias, importPath string) string {
	if alias != "" {
		return alias
	}
	segs := strings.Split(importPath, "/")
	last := segs[len(segs)-1]
	if len(segs) > 1 && len(last) > 1 && last[0] == 'v' && strings.Trim(last[1:], "0123456789") == "" {
		last = segs[len(segs)-2]
	}
	return strings.ReplaceAll(last, "-", "_")
}

func goBraceDelta(line string) int {
	s := line
	if strings.ContainsAny(line, "\"`'") { // no literal to blank out otherwise
		s = goStringLit.ReplaceAllString(line, `""`)
	}
	if i := strings.Index(s, "//"); i >= 0 {
		s = s[:i]
	}
	return strings.Count(s, "{") - strings.Count(s, "}")
}

// GoPackageDir is the directory of an import path inside the repository,
// given the repository's Go modules (module path -> directory). ok is false
// for a package outside every module, the standard library and dependencies.
func GoPackageDir(importPath string, modules map[string]string) (string, bool) {
	best, dir := "", ""
	for mod, d := range modules {
		if (importPath == mod || strings.HasPrefix(importPath, mod+"/")) && len(mod) > len(best) {
			best, dir = mod, d
		}
	}
	if best == "" {
		return "", false
	}
	rest := strings.TrimPrefix(strings.TrimPrefix(importPath, best), "/")
	return strings.TrimPrefix(path.Join(dir, rest), "./"), true
}

// GoModulePath reads the module path of a go.mod file.
func GoModulePath(gomod string) string {
	for _, l := range strings.Split(gomod, "\n") {
		l = strings.TrimSpace(l)
		if rest, ok := strings.CutPrefix(l, "module"); ok && (strings.HasPrefix(rest, " ") || strings.HasPrefix(rest, "\t")) {
			return strings.Trim(strings.TrimSpace(rest), `"`)
		}
	}
	return ""
}

// findIf is re.FindStringSubmatch when ok, the cheap test of a literal the
// pattern cannot match without, and nil otherwise.
func findIf(ok bool, re *relazy.Regexp, line string) []string {
	if !ok {
		return nil
	}
	return re.FindStringSubmatch(line)
}

// Unread reports whether a router the file hands on carries a prefix that was
// not read.
func (f GoRouterFile) Unread() bool {
	for _, fn := range f.Funcs {
		for _, c := range fn.Calls {
			if strings.Contains(c.Arg.Prefix, UnreadPart) {
				return true
			}
		}
	}
	return false
}
