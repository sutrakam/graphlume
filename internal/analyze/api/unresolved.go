package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # Paths the source states in a form that is not a literal
//
// `app.use(BASE, users)`, `@RequestMapping(Paths.USERS)` and
// `r.Group(cfg.Prefix)` each put a prefix on routes without writing it there.
// Leaving the prefix out reports "GET /x" for a route served at /api/x: a
// path that does not exist, stated as surely as one read whole. So a path
// expression is evaluated against the constants of its own file, and whatever
// stays unknown is written as UnreadPart, noted on the route and never high.

// UnreadPart stands for a stretch of a path the source states and this
// package could not read.
const UnreadPart = "…"

// The notes of a route that was not fully read. They are stored as the
// endpoint's doc, and all begin with model.UnreadRouteDoc.
const (
	UnreadPrefixDoc = model.UnreadRouteDoc + "a prefix it is served under is not a value the index could read, shown as " + UnreadPart
	UnreadPathDoc   = model.UnreadRouteDoc + "its path is not a value the index could read, shown as " + UnreadPart
	UnreadMethodDoc = model.UnreadRouteDoc + "its HTTP method is not a value the index could read, so it is listed as ANY"
	// UnreadMountDoc and SeveralMountsDoc are written by the passes that see
	// the whole run, and taken back by them when the mount changes.
	UnreadMountDoc   = model.UnreadRouteDoc + "the code that mounts it states a prefix the index could not read, shown as " + UnreadPart
	SeveralMountsDoc = model.UnreadRouteDoc + "it may be served under more than one prefix, so only the path its own file gives it is shown"
	UnfoundLoaderDoc = model.UnreadRouteDoc + "the code that loads its file under a prefix was not found, shown as " + UnreadPart
)

// IsMountNote reports whether a doc was written by a mount pass.
func IsMountNote(doc string) bool {
	return doc == UnreadMountDoc || doc == SeveralMountsDoc || doc == UnfoundLoaderDoc
}

// JSPathValue reads a path expression of a JS/TS file; what the file does not
// give is UnreadPart.
func JSPathValue(src, expr string) string {
	return readConsts(newCodeView(src, scanJS)).path(expr).val
}

// readPath is a path expression's value. full is false when a part of it was
// not read, and stands in val as UnreadPart.
type readPath struct {
	val  string
	full bool
}

// unreadNote is the note for a route's unread parts, "" when it has none. A
// path not read says more than a prefix not read, and a method is added to
// neither: one note is enough to send a reader to the line.
func unreadNote(prefix, path, method readPath) string {
	switch {
	case !path.full:
		return UnreadPathDoc
	case !prefix.full:
		return UnreadPrefixDoc
	case !method.full:
		return UnreadMethodDoc
	}
	return ""
}

var pathName = relazy.New(`^[A-Za-z_$][\w$]*(?:(?:\.|::)[A-Za-z_$][\w$]*)*$`)

// evalPath reads a path expression: string literals, names lookup knows,
// interpolations of those, and any of them joined with +.
func evalPath(expr string, lang scanLang, lookup func(string) (string, bool)) readPath {
	out := readPath{full: true}
	var b strings.Builder
	add := func(p readPath) {
		out.full = out.full && p.full
		if p.val == UnreadPart && strings.HasSuffix(b.String(), UnreadPart) {
			return
		}
		b.WriteString(p.val)
	}
	for _, part := range splitPathConcat(expr) {
		add(evalPathAtom(strings.TrimSpace(part), lang, lookup))
	}
	out.val = b.String()
	return out
}

func evalPathAtom(s string, lang scanLang, lookup func(string) (string, bool)) readPath {
	unread := readPath{val: UnreadPart}
	if len(s) >= 2 && s[0] == '`' && s[len(s)-1] == '`' && lang == scanJS {
		return interpolate(s[1:len(s)-1], lang, lookup)
	}
	if lit, ok := stringLiteral(s, lang); ok {
		if lang == scanKotlin && strings.Contains(lit, "$") {
			return interpolate(lit, lang, lookup)
		}
		return readPath{val: lit, full: true}
	}
	if pathName.MatchString(s) {
		if v, ok := lookup(s); ok {
			return readPath{val: v, full: true}
		}
		return unread
	}
	if len(s) > 2 && s[0] == '(' && balancedSegment(s) == s {
		return evalPath(s[1:len(s)-1], lang, lookup)
	}
	return unread
}

// interpolate fills in `${expr}`, and Kotlin's `$name`. A `\$` is a dollar.
func interpolate(body string, lang scanLang, lookup func(string) (string, bool)) readPath {
	out := readPath{full: true}
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		if body[i] == '\\' && i+1 < len(body) {
			b.WriteString(body[i : i+2])
			i++
			continue
		}
		if body[i] != '$' || i+1 >= len(body) {
			b.WriteByte(body[i])
			continue
		}
		expr, end := "", i
		if body[i+1] == '{' {
			close := strings.IndexByte(body[i:], '}')
			if close < 0 {
				return readPath{val: UnreadPart}
			}
			expr, end = body[i+2:i+close], i+close
		} else if lang == scanKotlin {
			for end+1 < len(body) && isIdentByte(body[end+1]) && body[end+1] != '$' {
				end++
			}
			expr = body[i+1 : end+1]
		}
		if expr == "" {
			b.WriteByte(body[i])
			continue
		}
		p := evalPath(expr, lang, lookup)
		out.full = out.full && p.full
		b.WriteString(p.val)
		i = end
	}
	out.val = b.String()
	return out
}

// splitPathConcat splits an expression at its top-level + signs.
func splitPathConcat(s string) []string {
	var parts []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			switch {
			case c == '\\':
				i++
			case c == quote:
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
		case '+':
			if depth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	return append(parts, s[start:])
}

// constSet is the string constants one file declares, by name and, where the
// language has them, by `Type.NAME`. Only declarations the language keeps from
// being reassigned are read. A name declared twice with different values is
// not known: which one a route sees depends on scopes this does not follow.
type constSet struct {
	lang  scanLang
	exprs map[string]string
	bad   map[string]bool
	busy  map[string]bool
}

var (
	javaConst   = relazy.New(`\bfinal\s+(?:static\s+)?String\s+(\w+)\s*=\s*([^;]+);`)
	kotlinConst = relazy.New(`\bconst\s+val\s+(\w+)\s*(?::\s*String\s*)?=\s*([^\n;]+)`)
	csharpConst = relazy.New(`\bconst\s+string\s+(\w+)\s*=\s*([^;]+);`)
	rustConst   = relazy.New(`\b(?:const|static)\s+(\w+)\s*:\s*&\s*(?:'\s*static\s+)?str\s*=\s*([^;]+);`)
	jsConst     = relazy.New(`\bconst\s+([A-Za-z_$][\w$]*)\s*(?::\s*[\w$]+\s*)?=\s*([^;\n]+)`)
	jsConstObj  = relazy.New(`\bconst\s+([A-Za-z_$][\w$]*)\s*=\s*\{([^{}]*)\}`)
	jsObjEntry  = relazy.New(`^\s*([A-Za-z_$][\w$]*)\s*:`)
	goConst     = relazy.New(`(?m)^[ \t]*const[ \t]+(\w+)(?:[ \t]+string)?[ \t]*=[ \t]*([^\n;]+)`)
	goConstOpen = relazy.New(`(?m)^[ \t]*const[ \t]*\(`)
	goConstLine = relazy.New(`(?m)^[ \t]*(\w+)(?:[ \t]+string)?[ \t]*=[ \t]*([^\n;]+)`)
	typeOpen    = relazy.New(`\b(?:class|interface|enum|record|object|struct)\s+(\w+)[^{;]*\{`)
)

// readConsts reads the constants of a file.
func readConsts(v *codeView) *constSet {
	c := &constSet{lang: v.lang, exprs: map[string]string{}, bad: map[string]bool{}, busy: map[string]bool{}}
	v.build()
	set := func(name, expr string) {
		if old, seen := c.exprs[name]; seen && old != expr {
			c.bad[name] = true
		}
		c.exprs[name] = expr
	}
	// Matched on the masked text, so a `;` in a string or a constant in a
	// comment is not one; the value is taken from the source at the offsets.
	read := func(re *relazy.Regexp, from, to int, qualify bool) {
		for _, m := range re.FindAllStringSubmatchIndex(v.code[from:to], -1) {
			name := v.code[from+m[2] : from+m[3]]
			masked := v.code[from+m[4] : from+m[5]]
			start := from + m[4]
			expr := v.text(start, start+len(strings.TrimRight(masked, " \t\r\n,")))
			set(name, expr)
			if !qualify {
				continue
			}
			if owner := v.enclosingType(start); owner != "" {
				set(owner+"."+name, expr)
			}
		}
	}
	all := len(v.code)
	switch v.lang {
	case scanJava:
		read(javaConst, 0, all, true)
	case scanKotlin:
		read(kotlinConst, 0, all, true)
	case scanCSharp:
		read(csharpConst, 0, all, true)
	case scanRust:
		read(rustConst, 0, all, false)
	case scanGo:
		read(goConst, 0, all, false)
		for _, m := range goConstOpen.FindAllStringIndex(v.code, -1) {
			if end, ok := v.pair[m[1]-1]; ok {
				read(goConstLine, m[1], end, false)
			}
		}
	case scanJS:
		read(jsConst, 0, all, false)
		for _, m := range jsConstObj.FindAllStringSubmatchIndex(v.code, -1) {
			for _, kv := range v.splitArgs(m[4], m[5]) {
				if k := jsObjEntry.FindStringSubmatchIndex(v.code[kv.Start:kv.End]); k != nil {
					set(v.code[m[2]:m[3]]+"."+v.code[kv.Start+k[2]:kv.Start+k[3]],
						strings.TrimSpace(v.text(kv.Start+k[1], kv.End)))
				}
			}
		}
	}
	return c
}

// enclosingType is the name of the innermost type whose body holds an offset.
func (v *codeView) enclosingType(at int) string {
	name := ""
	for _, m := range typeOpen.FindAllStringSubmatchIndex(v.code, -1) {
		if m[0] > at {
			break
		}
		if end, ok := v.pair[m[1]-1]; ok && end > at && m[1] <= at {
			name = v.code[m[2]:m[3]]
		}
	}
	return name
}

// lookup is a constant's value, when it is one string.
func (c *constSet) lookup(name string) (string, bool) {
	name = strings.ReplaceAll(name, "::", ".")
	expr, ok := c.exprs[name]
	if !ok || c.bad[name] || c.busy[name] {
		return "", false
	}
	c.busy[name] = true
	defer delete(c.busy, name)
	p := evalPath(expr, c.lang, c.lookup)
	return p.val, p.full
}

// path evaluates a path expression against the file's constants.
func (c *constSet) path(expr string) readPath { return evalPath(expr, c.lang, c.lookup) }

// values is every constant that is one string.
func (c *constSet) values() map[string]string {
	out := map[string]string{}
	for name := range c.exprs {
		if v, ok := c.lookup(name); ok {
			out[name] = v
		}
	}
	return out
}

// pathList evaluates an annotation argument that is one path or an array of
// them: `"/x"`, `{"/x", "/y"}`, `["/x", "/y"]`, `arrayOf("/x", "/y")`.
func (c *constSet) pathList(expr string) []readPath {
	items, isList := listItems(expr)
	if !isList {
		return []readPath{c.path(expr)}
	}
	var out []readPath
	for _, it := range items {
		out = append(out, c.path(it))
	}
	if len(out) == 0 {
		out = []readPath{{full: true}}
	}
	return out
}

// listItems splits a written array into its items. isList is false for any
// other expression.
func listItems(expr string) (items []string, isList bool) {
	expr = strings.TrimSpace(expr)
	if rest, ok := strings.CutPrefix(expr, "arrayOf"); ok {
		expr = strings.TrimSpace(rest)
		if !strings.HasPrefix(expr, "(") {
			return nil, false
		}
	} else if !strings.HasPrefix(expr, "{") && !strings.HasPrefix(expr, "[") {
		return nil, false
	}
	for _, it := range splitTopLevelArgs(expr[1:]) {
		if it != "" {
			items = append(items, it)
		}
	}
	return items, true
}

// annotationArg is an annotation's argument by name, or its positional one
// when none has a name of names. ok is false when it has neither.
func annotationArg(args []string, names ...string) (expr string, ok bool) {
	for _, a := range args {
		k, v, named := pyKeywordArg(a)
		if !named {
			if expr == "" {
				expr = a
			}
			continue
		}
		for _, n := range names {
			if k == n {
				return v, true
			}
		}
	}
	return expr, expr != ""
}
