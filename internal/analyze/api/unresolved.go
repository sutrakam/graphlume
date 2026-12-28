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
	UnfoundMountDoc  = model.UnreadRouteDoc + "no code that mounts its router was found, so only the path its own file gives it is shown"
	UnfoundLoaderDoc = model.UnreadRouteDoc + "the code that loads its file under a prefix was not found, shown as " + UnreadPart
)

// IsMountNote reports whether a doc was written by a mount pass.
func IsMountNote(doc string) bool {
	return doc == UnreadMountDoc || doc == SeveralMountsDoc || doc == UnfoundMountDoc || doc == UnfoundLoaderDoc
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
	return evalPathAt(expr, lang, lookup, 0)
}

func evalPathAt(expr string, lang scanLang, lookup func(string) (string, bool), depth int) readPath {
	unread := readPath{val: UnreadPart}
	if len(expr) > maxPathExpr || depth > maxPathDepth {
		return unread
	}
	out := readPath{full: true}
	var b strings.Builder
	for _, part := range splitPathConcat(expr) {
		p := evalPathAtom(strings.TrimSpace(part), lang, lookup, depth)
		out.full = out.full && p.full
		if p.val == UnreadPart && strings.HasSuffix(b.String(), UnreadPart) {
			continue
		}
		if b.Len()+len(p.val) > maxRoutePath {
			return unread
		}
		b.WriteString(p.val)
	}
	out.val = b.String()
	return out
}

func evalPathAtom(s string, lang scanLang, lookup func(string) (string, bool), depth int) readPath {
	unread := readPath{val: UnreadPart}
	if len(s) >= 2 && s[0] == '`' && s[len(s)-1] == '`' && lang == scanJS {
		return interpolate(s[1:len(s)-1], lang, lookup, depth)
	}
	if lit, ok := stringLiteral(s, lang); ok {
		if lang == scanKotlin && strings.Contains(lit, "$") {
			return interpolate(lit, lang, lookup, depth)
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
		return evalPathAt(s[1:len(s)-1], lang, lookup, depth+1)
	}
	return unread
}

// interpolate fills in `${expr}`, and Kotlin's `$name`. A `\$` is a dollar.
func interpolate(body string, lang scanLang, lookup func(string) (string, bool), depth int) readPath {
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
		p := evalPathAt(expr, lang, lookup, depth+1)
		out.full = out.full && p.full
		if b.Len()+len(p.val) > maxRoutePath {
			return readPath{val: UnreadPart}
		}
		b.WriteString(p.val)
		i = end
	}
	out.val = b.String()
	return out
}

// isURL reports whether s is an absolute URL, and not a path that holds one.
func isURL(s string) bool {
	scheme, _, ok := strings.Cut(s, "://")
	return ok && !strings.Contains(scheme, "/")
}

// splitPathConcat splits an expression at its top-level + signs.
func splitPathConcat(s string) []string {
	var parts []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			switch c {
			case '\\':
				i++
			case quote:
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
	vals  map[string]string // each constant that is one string, once resolved
	text  map[string]bool   // JS variables that hold a string and are assigned again
}

var (
	javaConst   = relazy.New(`\bfinal\s+(?:static\s+)?String\s+(\w+)\s*=\s*([^;]+);`)
	javaField   = relazy.New(`\bString\s+(\w+)\s*=\s*([^;]+);`)
	javaIface   = relazy.New(`\binterface\s+\w+[^{};]*\{$`)
	kotlinConst = relazy.New(`\bconst\s+val\s+(\w+)\s*(?::\s*String\s*)?=\s*([^\n;]+)`)
	csharpConst = relazy.New(`\bconst\s+string\s+(\w+)\s*=\s*([^;]+);`)
	rustConst   = relazy.New(`\b(?:const|static)\s+(\w+)\s*:\s*&\s*(?:'\s*static\s+)?str\s*=\s*([^;]+);`)
	jsConst     = relazy.New(`\bconst\s+([A-Za-z_$][\w$]*)\s*(?::\s*[\w$]+\s*)?=\s*([^;\n]+)`)
	jsConstObj  = relazy.New(`\bconst\s+([A-Za-z_$][\w$]*)\s*(?::\s*[\w$.<>\[\], ]+)?=\s*(?:Object\s*\.\s*freeze\s*\(\s*)?\{|(?:\bexport\s+default|\bmodule\s*\.\s*exports\s*=)\s*\{`)
	jsExportSet = relazy.New("(?m)^\\s*(?:module\\s*\\.\\s*)?exports\\s*\\.\\s*([A-Za-z_$][\\w$]*)\\s*=\\s*(['\"`][^;\\n]*)")
	jsLet       = relazy.New("\\b(?:let|var)\\s+([A-Za-z_$][\\w$]*)\\s*(?::\\s*string\\s*)?=\\s*(['\"`][^;\\n]*)")
	jsField     = relazy.New("(?m)^\\s*(?:(?:public|private|protected|readonly|static)\\s+)*([A-Za-z_$][\\w$]*)\\s*(?::\\s*string\\s*)?=\\s*(['\"`][^;\\n]*)")
	jsAssigned  = relazy.New(`(?:^|[^\w$.])((?:this\s*\.\s*)?[A-Za-z_$][\w$]*)\s*(?:\+=|=[^=>])`)
	jsObjEntry  = relazy.New(`^\s*([A-Za-z_$][\w$]*)\s*:`)
	goConst     = relazy.New(`(?m)^[ \t]*const[ \t]+(\w+)(?:[ \t]+string)?[ \t]*=[ \t]*([^\n;]+)`)
	goConstOpen = relazy.New(`(?m)^[ \t]*const[ \t]*\(`)
	goConstLine = relazy.New(`(?m)^[ \t]*(\w+)(?:[ \t]+string)?[ \t]*=[ \t]*([^\n;]+)`)
	typeOpen    = relazy.New(`\b(?:class|interface|enum|record|object|struct)\s+(\w+)[^{;]*\{`)
)

// readConsts reads the constants of a file.
func readConsts(v *codeView) *constSet {
	c := &constSet{lang: v.lang, exprs: map[string]string{}, bad: map[string]bool{}}
	v.build()
	set := func(name, expr string) {
		if old, seen := c.exprs[name]; seen && old != expr {
			c.bad[name] = true
		}
		c.exprs[name] = expr
	}
	// Matched on the masked text, so a `;` in a string or a constant in a
	// comment is not one; the value is taken from the source at the offsets.
	var types nestedSpans
	var typeNames map[int]string
	read := func(re *relazy.Regexp, from, to int, qualify bool) {
		if qualify && typeNames == nil {
			types, typeNames = v.typeSpans()
		}
		for _, m := range re.FindAllStringSubmatchIndex(v.code[from:to], -1) {
			name := v.code[from+m[2] : from+m[3]]
			masked := v.code[from+m[4] : from+m[5]]
			start := from + m[4]
			expr := v.text(start, start+len(strings.TrimRight(masked, " \t\r\n,")))
			set(name, expr)
			if !qualify {
				continue
			}
			if in := types.at(start); in >= 0 {
				set(typeNames[types.spans[in].Start]+"."+name, expr)
			}
		}
	}
	all := len(v.code)
	switch v.lang {
	case scanJava:
		read(javaConst, 0, all, true)
		if strings.Contains(v.code, "interface") {
			// A field of an interface is static and final without saying so.
			types, typeNames = v.typeSpans()
			for _, m := range javaField.FindAllStringSubmatchIndex(v.code, -1) {
				in := types.at(m[2])
				if in < 0 || !v.isInterface(types.spans[in].Start) || strings.Count(v.code[types.spans[in].Start:m[2]], "{") != strings.Count(v.code[types.spans[in].Start:m[2]], "}") {
					continue
				}
				name, expr := v.code[m[2]:m[3]], v.text(m[4], m[4]+len(strings.TrimRight(v.code[m[4]:m[5]], " \t\r\n")))
				set(name, expr)
				set(typeNames[types.spans[in].Start]+"."+name, expr)
			}
		}
	case scanKotlin:
		read(kotlinConst, 0, all, true)
	case scanCSharp:
		read(csharpConst, 0, all, true)
	case scanRust:
		read(rustConst, 0, all, false)
	case scanGo:
		read(goConst, 0, all, false)
		done := 0
		for _, m := range goConstOpen.FindAllStringIndex(v.code, -1) {
			if end, ok := v.pair[m[1]-1]; ok && end > done {
				done = end // a block is not read again for one written in it
				read(goConstLine, m[1], end, false)
			}
		}
	case scanJS:
		read(jsConst, 0, all, false)
		read(jsExportSet, 0, all, false)
		for _, m := range jsConstObj.FindAllStringSubmatchIndex(v.code, -1) {
			name := defaultObject
			if m[2] >= 0 {
				name = v.code[m[2]:m[3]]
			}
			v.objectConsts(name, m[1]-1, 0, set)
		}
		c.jsVariables(v, set)
	}
	return c
}

// defaultObject names the object a JS module exports as its default.
const defaultObject = "<default>"

// objectConsts reads the entries of an object literal, and of those in it, as
// `name.key` and `name.key.key`.
func (v *codeView) objectConsts(name string, open, depth int, set func(name, expr string)) {
	end, ok := v.pair[open]
	if !ok || depth > 4 {
		return
	}
	for _, kv := range v.splitArgs(open+1, end) {
		k := jsObjEntry.FindStringSubmatchIndex(v.code[kv.Start:kv.End])
		if k == nil {
			continue
		}
		key := name + "." + v.code[kv.Start+k[2]:kv.Start+k[3]]
		at := kv.Start + k[1]
		for at < kv.End && strings.IndexByte(" \t\r\n", v.code[at]) >= 0 {
			at++
		}
		if at < kv.End && v.code[at] == '{' {
			v.objectConsts(key, at, depth+1, set)
			continue
		}
		set(key, strings.TrimSpace(v.text(at, kv.End)))
	}
}

// jsVariables reads the strings of `let` and `var` variables and of class
// fields (as this.name) that nothing assigns again.
func (c *constSet) jsVariables(v *codeView, set func(name, expr string)) {
	lets := jsLet.FindAllStringSubmatchIndex(v.code, -1)
	var fields [][]int
	if strings.Contains(v.code, "class") && strings.Contains(v.code, "this.") {
		fields = jsField.FindAllStringSubmatchIndex(v.code, -1)
	}
	if len(lets) == 0 && len(fields) == 0 {
		return
	}
	times := map[string]int{}
	for _, m := range jsAssigned.FindAllStringSubmatch(v.code, -1) {
		times[strings.Join(strings.Fields(strings.ReplaceAll(m[1], ".", " . ")), "")]++
	}
	c.text = map[string]bool{}
	for _, m := range lets {
		name := v.code[m[2]:m[3]]
		if times[name] == 1 {
			set(name, strings.TrimSpace(v.text(m[4], m[5])))
		} else {
			c.text[name] = true
		}
	}
	if len(fields) == 0 {
		return
	}
	types, _ := v.typeSpans()
	for _, m := range fields {
		if name := v.code[m[2]:m[3]]; types.at(m[2]) >= 0 && times["this."+name] == 0 {
			set("this."+name, strings.TrimSpace(v.text(m[4], m[5])))
		}
	}
}

// typeSpans is the body of each type of a file, and its name by where the
// body starts.
func (v *codeView) typeSpans() (nestedSpans, map[int]string) {
	var spans []scanArg
	names := map[int]string{}
	for _, m := range typeOpen.FindAllStringSubmatchIndex(v.code, -1) {
		if end, ok := v.pair[m[1]-1]; ok {
			spans = append(spans, scanArg{m[1], end})
			names[m[1]] = v.code[m[2]:m[3]]
		}
	}
	return newNestedSpans(spans), names
}

// isInterface reports whether the type whose body starts at an offset is an
// interface.
func (v *codeView) isInterface(body int) bool {
	return javaIface.MatchString(v.code[max(0, body-300):body])
}

// lookup is a constant's value, when it is one string.
func (c *constSet) lookup(name string) (string, bool) {
	if m := goVerbConst.FindStringSubmatch(name); m != nil && c.lang == scanGo {
		return strings.ToUpper(m[1]), true // net/http's own constants
	}
	v, ok := c.values()[strings.ReplaceAll(name, "::", ".")]
	return v, ok
}

// path evaluates a path expression against the file's constants.
func (c *constSet) path(expr string) readPath { return evalPath(expr, c.lang, c.lookup) }

// values is every constant that is one string. Each round resolves those whose
// expression names only constants of the rounds before it, so a constant is
// evaluated a bounded number of times however they refer to one another, and
// one defined through itself is never known.
func (c *constSet) values() map[string]string {
	if c.vals != nil {
		return c.vals
	}
	c.vals = map[string]string{}
	known := func(name string) (string, bool) {
		v, ok := c.vals[strings.ReplaceAll(name, "::", ".")]
		return v, ok
	}
	var pending []string
	for name := range c.exprs {
		if !c.bad[name] {
			pending = append(pending, name)
		}
	}
	for round := 0; round < maxPathDepth && len(pending) > 0; round++ {
		found := map[string]string{}
		var left []string
		for _, name := range pending {
			if p := evalPath(c.exprs[name], c.lang, known); p.full {
				found[name] = p.val
			} else {
				left = append(left, name)
			}
		}
		if len(found) == 0 {
			break
		}
		for name, val := range found {
			c.vals[name] = val
		}
		pending = left
	}
	return c.vals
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
