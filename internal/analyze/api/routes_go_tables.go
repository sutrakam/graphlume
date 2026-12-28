package api

import (
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// goPatternPath is the path of a net/http pattern: without the host it may
// begin with, and without the {$} that ends one matching exactly.
func goPatternPath(p string) string {
	if !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, UnreadPart) {
		if m := goHostPattern.FindStringSubmatch(p); m != nil {
			p = m[1]
		}
	}
	return strings.TrimSuffix(p, "{$}")
}

// Routes registered from a table:
//
//	for path, h := range map[string]http.HandlerFunc{"/a": a} { mux.HandleFunc(path, h) }
//	for _, r := range routes { mux.HandleFunc(r.pattern, r.handler) }
//
// with the table written in the file. Each row is a route. A table filled in
// some other way leaves the registration with a path that is not read.

type goLoop struct {
	key, val   string
	start, end int
	rows       []map[string]string // each name or field the loop gives, by row
}

type goTables struct{ loops []goLoop }

var (
	goRangeLoop  = relazy.New(`\bfor\s+(\w+)\s*(?:,\s*(\w+)\s*)?:=\s*range\s+`)
	goStructType = relazy.New(`(?m)^\s*(?:type\s+)?(\w+)\s+struct\s*\{`)
	goFieldLine  = relazy.New(`^\s*(\w+(?:\s*,\s*\w+)*)\s+\S`)
	goTableType  = relazy.New(`^(?:\[\d*\]|\[\.\.\.\]|map\[\w+\])\s*\*?(?:struct\s*(\{)|([\w.]+)\s*(\{)|func\s*\([^)]*\)\s*(\{))`)
)

// maxTableRows is the most rows of a table read as routes.
const maxTableRows = 512

func readGoTables(v *codeView) *goTables {
	t := &goTables{}
	v.build()
	if !strings.Contains(v.code, "range") {
		return t
	}
	for _, m := range goRangeLoop.FindAllStringSubmatchIndex(v.code, -1) {
		loop := goLoop{key: v.code[m[2]:m[3]]}
		if m[4] >= 0 {
			loop.val = v.code[m[4]:m[5]]
		}
		at := m[1]
		var open int
		if head := goTableType.FindStringIndex(v.code[at:]); head != nil {
			loop.rows, open = goTableRows(v, at, loop.key, loop.val)
		} else {
			name := at
			for name < len(v.code) && isIdentByte(v.code[name]) {
				name++
			}
			if name == at {
				continue
			}
			open = name
			if def := goTableOf(v, v.code[at:name]); def >= 0 {
				loop.rows, _ = goTableRows(v, def, loop.key, loop.val)
			}
		}
		if open < 0 || len(loop.rows) == 0 {
			continue
		}
		body := strings.IndexByte(v.code[open:], '{')
		if body < 0 || strings.TrimSpace(v.code[open:open+body]) != "" {
			continue
		}
		if end, ok := v.pair[open+body]; ok {
			loop.start, loop.end = open+body, end
			t.loops = append(t.loops, loop)
		}
	}
	return t
}

// goTableOf is where the literal a name holds is written: its only
// assignment, with nothing appended to it.
func goTableOf(v *codeView, name string) int {
	at := -1
	for from := 0; ; {
		i := strings.Index(v.code[from:], name)
		if i < 0 {
			return at
		}
		i += from
		from = i + len(name)
		if i > 0 && (isIdentByte(v.code[i-1]) || v.code[i-1] == '.') || from < len(v.code) && isIdentByte(v.code[from]) {
			continue
		}
		rest := strings.TrimLeft(v.code[from:], " \t")
		eq := strings.TrimPrefix(rest, ":")
		if !strings.HasPrefix(eq, "=") || strings.HasPrefix(eq, "==") {
			if strings.HasPrefix(rest, "[") && !strings.HasPrefix(rest, "[]") {
				return -1 // name[k] = v
			}
			continue
		}
		if at >= 0 {
			return -1
		}
		at = len(v.code) - len(strings.TrimLeft(eq[1:], " \t"))
	}
}

// goTableRows reads the literal at an offset, and where it ends.
func goTableRows(v *codeView, at int, key, val string) ([]map[string]string, int) {
	m := goTableType.FindStringSubmatchIndex(v.code[at:])
	if m == nil {
		return nil, -1
	}
	var fields []string
	var open int
	switch {
	case m[2] >= 0:
		end, ok := v.pair[at+m[2]]
		if !ok {
			return nil, -1
		}
		fields = goStructFields(v.code[at+m[2]+1 : end])
		if open = end + 1 + strings.IndexByte(v.code[end+1:], '{'); open <= end {
			return nil, -1
		}
	case m[4] >= 0:
		open = at + m[6]
		name := v.code[at+m[4] : at+m[5]]
		for _, d := range goStructType.FindAllStringSubmatchIndex(v.code, -1) {
			if v.code[d[2]:d[3]] == name {
				if end, ok := v.pair[d[1]-1]; ok {
					fields = goStructFields(v.code[d[1]:end])
				}
			}
		}
	default:
		open = at + m[8]
	}
	end, ok := v.pair[open]
	if !ok {
		return nil, -1
	}
	isMap := strings.HasPrefix(v.code[at:], "map")
	var rows []map[string]string
	for n, item := range v.splitArgs(open+1, end) {
		if n >= maxTableRows {
			return nil, end + 1
		}
		row := map[string]string{}
		value := item
		if isMap {
			colon := topColon(v.code, item)
			if colon < 0 {
				return nil, end + 1
			}
			row[key] = strings.TrimSpace(v.text(item.Start, colon))
			value = trimmedArg(v, colon+1, item.End)
		}
		if val != "" {
			brace := strings.IndexByte(v.code[value.Start:value.End], '{')
			if brace >= 0 && len(fields) > 0 && value.Start+brace < value.End {
				b := value.Start + brace
				if e, ok := v.pair[b]; ok {
					for k, f := range v.splitArgs(b+1, e) {
						if c := topColon(v.code, f); c >= 0 {
							row[val+"."+strings.TrimSpace(v.text(f.Start, c))] = strings.TrimSpace(v.text(c+1, f.End))
						} else if k < len(fields) {
							row[val+"."+fields[k]] = strings.TrimSpace(v.arg(f))
						}
					}
				}
			} else {
				row[val] = strings.TrimSpace(v.arg(value))
			}
		}
		rows = append(rows, row)
	}
	return rows, end + 1
}

func trimmedArg(v *codeView, from, to int) scanArg {
	for from < to && strings.IndexByte(" \t\r\n", v.code[from]) >= 0 {
		from++
	}
	return scanArg{from, to}
}

// topColon is the colon of a `key: value` element, outside any bracket.
func topColon(code string, a scanArg) int {
	depth := 0
	for i := a.Start; i < a.End; i++ {
		switch code[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ':':
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func goStructFields(body string) []string {
	var out []string
	for _, l := range strings.FieldsFunc(body, func(r rune) bool { return r == '\n' || r == ';' }) {
		if m := goFieldLine.FindStringSubmatch(l); m != nil {
			for _, f := range strings.Split(m[1], ",") {
				out = append(out, strings.TrimSpace(f))
			}
		}
	}
	return out
}

// rowsFor is the arguments of a registration for each row of the table its
// loop goes over, nil when none of them is the loop's.
func (t *goTables) rowsFor(c scanCall, args []string) [][]string {
	for k := len(t.loops) - 1; k >= 0; k-- {
		loop := t.loops[k]
		if c.NameStart < loop.start || c.NameStart > loop.end {
			continue
		}
		var out [][]string
		for _, row := range loop.rows {
			got := make([]string, len(args))
			used := false
			for i, a := range args {
				got[i] = a
				if v, ok := row[a]; ok {
					got[i], used = v, true
				}
			}
			if !used {
				return nil
			}
			out = append(out, got)
		}
		return out
	}
	return nil
}

// goTableRoute is the routes one row registers.
func goTableRoute(row, args []string, pathAt, handlerAt int, call string, fw Framework, consts *constSet, router GoRouterVar, isRouter bool, r Route) []Route {
	path := consts.path(row[pathAt])
	verbs, readMethod := []string{""}, true
	switch {
	case pathAt == 1:
		verbs, readMethod = goVerbs(row[:1], consts)
	case httpMethods[strings.ToUpper(call)]:
		verbs = []string{strings.ToUpper(call)}
	}
	if !path.full && !isRouter && !strings.Contains(path.val, "/") || isURL(path.val) {
		return nil
	}
	if fw == FrameworkGoHTTP {
		if pm := goPatternMethod.FindStringSubmatch(path.val); pm != nil {
			if !httpMethods[pm[1]] {
				return nil
			}
			verbs, path.val = []string{pm[1]}, pm[2]
		}
		path.val = goPatternPath(path.val)
	}
	if path.full && !strings.HasPrefix(path.val, "/") && !isRouter {
		return nil
	}
	r.Framework, r.Path = fw, joinRoutePath(router.Prefix, path.val)
	if r.Path == "" {
		r.Path = "/"
	}
	r.Unresolved = unreadNote(readPath{full: !strings.Contains(router.Prefix, UnreadPart)}, path, readPath{full: readMethod})
	if m := goHandlerArg.FindStringSubmatch(row[handlerAt]); m != nil && m[1] != "func" && row[handlerAt] != args[handlerAt] {
		r.Handler = lastIdent(m[1])
		r.HandlerSelector = strings.Contains(m[1], ".")
	}
	var out []Route
	for _, verb := range verbs {
		r.Method = verb
		out = append(out, r)
	}
	return out
}

// Generated grpc-gateway code registers a compiled pattern:
//
//	mux.Handle("GET", pattern_Users_Get_0, func(...) {...})
//	pattern_Users_Get_0 = runtime.MustPattern(runtime.NewPattern(1, []int{2, 0, 1, 0}, []string{"v1"}, ""))
//
// The pattern is a small program over a stack, which gives the path back
// (runtime/pattern.go of the gateway). A pattern that does not run to one
// path is left out.

var goGatewayPattern = relazy.New(`\b(pattern_\w+)\s*=\s*runtime\.MustPattern\(\s*runtime\.NewPattern\(\s*1\s*,\s*\[\]int\{([^}]*)\}\s*,\s*\[\]string\{([^}]*)\}\s*,\s*"([^"]*)"`)

func goGatewayRoutes(v *codeView) []Route {
	if !strings.Contains(v.src, "runtime.NewPattern(") {
		return nil
	}
	paths := map[string]string{}
	for _, m := range goGatewayPattern.FindAllStringSubmatch(v.src, -1) {
		var pool []string
		for _, q := range quotedString.FindAllStringSubmatch(m[3], -1) {
			pool = append(pool, q[1])
		}
		if p, ok := gatewayPath(m[2], pool, m[4]); ok {
			paths[m[1]] = p
		}
	}
	var out []Route
	seen := map[string]bool{} // the server's and the client's registration are one route
	none := &constSet{lang: scanGo}
	for _, c := range v.allCalls() {
		if c.Name != "Handle" || len(c.Args) != 3 {
			continue
		}
		p, ok := paths[strings.TrimSpace(v.arg(c.Args[1]))]
		verb, isVerb := goVerb(v.arg(c.Args[0]), none)
		if !ok || !isVerb || !httpMethods[verb] || seen[verb+" "+p] {
			continue
		}
		seen[verb+" "+p] = true
		r := Route{Method: verb, Path: p, Framework: FrameworkGoHTTP, Line: v.line(c.NameStart), Confidence: model.ConfidenceHigh}
		if v.funcLiteral(c.Args[2]) {
			r.setInline(v.inlineSpanAt(c.Args[2]))
		}
		out = append(out, r)
	}
	return out
}

func gatewayPath(ops string, pool []string, verb string) (string, bool) {
	const (
		nop = iota
		push
		litPush
		pushM
		concat
		capture
	)
	var code []int
	for _, f := range strings.Split(ops, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(f))
		if err != nil {
			return "", false
		}
		code = append(code, n)
	}
	var stack []string
	for i := 0; i+1 < len(code); i += 2 {
		n := code[i+1]
		switch code[i] {
		case nop:
		case push:
			stack = append(stack, "*")
		case pushM:
			stack = append(stack, "**")
		case litPush:
			if n < 0 || n >= len(pool) {
				return "", false
			}
			stack = append(stack, pool[n])
		case concat:
			if n <= 0 || n > len(stack) {
				return "", false
			}
			stack = append(stack[:len(stack)-n], strings.Join(stack[len(stack)-n:], "/"))
		case capture:
			if len(stack) == 0 || n < 0 || n >= len(pool) {
				return "", false
			}
			name := pool[n]
			if top := stack[len(stack)-1]; top != "*" {
				name += "=" + top
			}
			stack[len(stack)-1] = "{" + name + "}"
		default:
			return "", false
		}
	}
	if len(stack) == 0 {
		return "", false
	}
	p := "/" + strings.Join(stack, "/")
	if verb != "" {
		p += ":" + verb
	}
	return p, true
}
