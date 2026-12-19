package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Go middleware, read for the route guard pass (pipeline.LinkRouteGuards).
//
// A Go router runs the middleware a router variable was given before the
// routes registered on it after that point, and on every group derived from
// it: gin and echo `g.Use(mw)`, echo `e.Pre(mw)`, echo and gin
// `r.Group("/p", mw)`, chi `r.Use(mw)` inside a Route closure. GoRouters
// records each with the router variable it is attached to, reduced to the
// root and prefix as routes are, so the pass can tell which routes of the
// function come after it and are on it or below it, and hand them on to the
// functions the router is passed to.

// GoRouterUse is middleware attached to a router variable.
type GoRouterUse struct {
	Line int
	Var  GoRouterVar
	// Args are the middleware expressions as written, one per argument.
	Args []string
	// Written is the call as written, on one line.
	Written string
}

// GoRouterInit is a router variable initialised from a call to a function
// that returns a router: `e := router.New()`.
type GoRouterInit struct {
	Var  string
	Qual string
	Func string
	Line int
}

var (
	goUseCall      = relazy.New(`\b(\w+)\s*\.\s*(Use|Pre)\s*\(`)
	goGroupMwCall  = relazy.New(`\b(\w+)\s*:?=\s*(\w+)\s*\.\s*Group\s*\(\s*"([^"]*)"\s*,`)
	goInitCall     = relazy.New(`^(\w+)\s*:?=\s*(?:(\w+)\s*\.\s*)?(\w+)\s*\(\s*\)\s*$`)
	goGinDefault   = relazy.New(`\b(\w+)\s*:?=\s*gin\.Default\s*\(`)
	goLocalAssign  = relazy.New(`^(\w+)\s*:?=\s*(.+)$`)
	goGRPCServer   = relazy.New(`\b(\w+)\s*:?=\s*grpc\.NewServer\s*\(`)
	goGRPCRegister = relazy.New(`\bRegister(\w+)Server\s*\(\s*(\w+)\s*,`)
)

// SplitCallArgs reads the arguments of the call whose opening parenthesis is
// at text[open], across lines, and returns each argument trimmed and the
// index just past the closing parenthesis (-1 when it does not close).
func SplitCallArgs(text string, open int) ([]string, int) {
	depth := 0
	var args []string
	start := open + 1
	var quote byte
	for i := open; i < len(text); i++ {
		c := text[i]
		if quote != 0 {
			if c == '\\' && quote != '`' {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			quote = c
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				if a := strings.TrimSpace(text[start:i]); a != "" {
					args = append(args, a)
				}
				return args, i + 1
			}
		case ',':
			if depth == 1 {
				if a := strings.TrimSpace(text[start:i]); a != "" {
					args = append(args, a)
				}
				start = i + 1
			}
		}
	}
	return args, -1
}

// GoGuardFile is what one Go file says about middleware: the uses of each
// function (keyed as GoRouterFile.Funcs), the router variables initialised
// from a function that returns a router, the local values a middleware
// argument may name, and the gRPC servers built with interceptors.
type GoGuardFile struct {
	Uses  map[string][]GoRouterUse
	Inits map[string][]GoRouterInit
	// Locals maps a function and a local name to the expression it was
	// assigned: jwtMiddleware := middleware.JWT(secret).
	Locals map[string]map[string]string
	// GRPC lists the services registered on a server built with
	// interceptors, with the interceptors.
	GRPC []GoGRPCGuards
}

// GoGRPCGuards is a gRPC server's interceptors and the services it serves.
type GoGRPCGuards struct {
	Services []string
	// Interceptors are the arguments of grpc.UnaryInterceptor,
	// StreamInterceptor and their Chain forms, in order, with the option
	// they came from.
	Interceptors []GoInterceptor
}

// GoInterceptor is one interceptor a gRPC server option installs.
type GoInterceptor struct {
	Name, Option string
	Line         int
	Stream       bool
}

// GoGuards reads one Go file's middleware. sites is GoRouters' reading of
// the same file, so a router variable resolves as its routes do.
func GoGuards(src []byte) GoGuardFile {
	text := string(src)
	lines := strings.Split(text, "\n")
	offsets := make([]int, len(lines)+1)
	for i, l := range lines {
		offsets[i+1] = offsets[i] + len(l) + 1
	}
	out := GoGuardFile{Uses: map[string][]GoRouterUse{}, Inits: map[string][]GoRouterInit{}, Locals: map[string]map[string]string{}}
	rf := goRouterScopes(lines)
	type srv struct {
		v     string
		inter []GoInterceptor
	}
	var servers []srv
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		fnKey, resolveAt := rf.at(i)
		if fnKey == "" {
			continue
		}
		if strings.Contains(line, "Use") || strings.Contains(line, "Pre") {
			for _, m := range goUseCall.FindAllStringSubmatchIndex(raw, -1) {
				name := raw[m[2]:m[3]]
				v, ok := resolveAt(name)
				if !ok {
					continue
				}
				args, end := SplitCallArgs(text, offsets[i]+m[1]-1)
				if len(args) == 0 {
					continue
				}
				written := oneLine(text[offsets[i]+m[0] : max(end, offsets[i]+m[1])])
				out.Uses[fnKey] = append(out.Uses[fnKey], GoRouterUse{Line: i + 1, Var: v, Args: args, Written: written})
			}
		}
		if strings.Contains(line, "Group") {
			if m := goGroupMwCall.FindStringSubmatchIndex(raw); m != nil {
				parent := raw[m[4]:m[5]]
				if v, ok := resolveAt(parent); ok {
					open := strings.Index(raw[m[0]:], "(") + m[0]
					args, end := SplitCallArgs(text, offsets[i]+open)
					if len(args) > 1 {
						gv := GoRouterVar{Root: v.Root, Prefix: joinRoutePath(v.Prefix, raw[m[6]:m[7]]), Chain: v.derive(raw[m[2]:m[3]])}
						out.Uses[fnKey] = append(out.Uses[fnKey], GoRouterUse{Line: i + 1, Var: gv, Args: args[1:],
							Written: oneLine(text[offsets[i]+m[0] : max(end, offsets[i]+open+1)])})
					}
				}
			}
		}
		if m := goGinDefault.FindStringSubmatch(line); m != nil {
			out.Uses[fnKey] = append(out.Uses[fnKey], GoRouterUse{Line: i + 1, Var: GoRouterVar{Root: m[1]},
				Args: []string{"gin.Logger()", "gin.Recovery()"}, Written: "gin.Default()"})
		}
		if m := goInitCall.FindStringSubmatch(line); m != nil && m[3] != "" {
			out.Inits[fnKey] = append(out.Inits[fnKey], GoRouterInit{Var: m[1], Qual: m[2], Func: m[3], Line: i + 1})
		}
		if m := goLocalAssign.FindStringSubmatch(line); m != nil {
			if out.Locals[fnKey] == nil {
				out.Locals[fnKey] = map[string]string{}
			}
			out.Locals[fnKey][m[1]] = strings.TrimSpace(m[2])
		}
		if strings.Contains(line, "grpc.NewServer") {
			if m := goGRPCServer.FindStringSubmatchIndex(raw); m != nil {
				open := strings.Index(raw[m[0]:], "(") + m[0] // NewServer's own parenthesis
				args, _ := SplitCallArgs(text, offsets[i]+open)
				s := srv{v: raw[m[2]:m[3]]}
				for _, a := range args {
					opt, rest, ok := strings.Cut(a, "(")
					if !ok {
						continue
					}
					opt = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(opt), "grpc."))
					if !strings.HasSuffix(opt, "Interceptor") {
						continue
					}
					inner, _ := SplitCallArgs("("+rest, 0)
					for _, in := range inner {
						s.inter = append(s.inter, GoInterceptor{Name: in, Option: opt, Line: i + 1, Stream: strings.Contains(opt, "Stream")})
					}
				}
				if len(s.inter) > 0 {
					servers = append(servers, s)
				}
			}
		}
		if strings.Contains(line, "Register") && len(servers) > 0 {
			for _, m := range goGRPCRegister.FindAllStringSubmatch(line, -1) {
				for j := range servers {
					if servers[j].v == m[2] {
						out.GRPC = append(out.GRPC, GoGRPCGuards{Services: []string{m[1]}, Interceptors: servers[j].inter})
					}
				}
			}
		}
	}
	return out
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// goScopes answers, for a line, the function it is in and how a router
// name resolves there, as GoRouters reads them.
type goScopes struct {
	fn  []string
	res []func(string) (GoRouterVar, bool)
}

func (g goScopes) at(i int) (string, func(string) (GoRouterVar, bool)) {
	if i >= len(g.fn) {
		return "", nil
	}
	return g.fn[i], g.res[i]
}

// goRouterScopes runs GoRouters' scope tracking and keeps, per line, the
// function and a resolver over the router variables in scope at that line.
func goRouterScopes(lines []string) goScopes {
	g := goScopes{fn: make([]string, len(lines)), res: make([]func(string) (GoRouterVar, bool), len(lines))}
	walkGoRouterScopes(lines, func(i int, fn string, resolve func(string) (GoRouterVar, bool)) {
		g.fn[i] = fn
		// The resolver closes over state that changes as the walk goes on:
		// take a snapshot of what it answers for the names on this line.
		snap := map[string]GoRouterVar{}
		ok := map[string]bool{}
		for _, w := range goIdents(lines[i]) {
			v, found := resolve(w)
			snap[w], ok[w] = v, found
		}
		g.res[i] = func(name string) (GoRouterVar, bool) { return snap[name], ok[name] }
	})
	return g
}

var goIdentRe = relazy.New(`\b[A-Za-z_]\w*\b`)

func goIdents(s string) []string { return goIdentRe.FindAllString(s, -1) }
