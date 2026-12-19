package api

import (
	"path"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// ---------------------------------------------------------------- UI routes
//
// A client-side router maps a URL (or, on mobile, a screen name) to the
// component it shows. That is a page of the application, not an HTTP route
// the service answers, so it is recorded under its own method, PAGE, and
// reported apart from the HTTP endpoints: a client call never binds to it and
// an OpenAPI spec is never compared with it.
//
// Read here, from the router's own syntax in a file that imports the router:
//   - a route table, an array of objects with a `path` and one of
//     `component`, `Component`, `element`, `loadComponent`, `lazy` or
//     `loadChildren` (vue-router, Angular Router, React Router data routers),
//     with `children` joined onto the parent's path;
//   - JSX `<Route path element>` (React Router) and `<X.Screen name component>`
//     (React Navigation).
//
// What the file cannot settle is written so a whole-run pass can finish it
// (pipeline.BindUIRoutes): a lazily imported component is the handler
// "import:<file>", a lazily loaded child table "children:<file>", and a path
// read from a constant object is spelled "${obj.key.path}".

// UIRouteMethod is the method every client-side page route is recorded under.
const UIRouteMethod = "PAGE"

// UI route handler prefixes, read by pipeline.BindUIRoutes.
const (
	UIImportPrefix   = "import:"
	UIChildrenPrefix = "children:"
)

// IsUIRouteSignature reports whether an endpoint signature ("PAGE /x") is a
// client-side page route rather than an HTTP route.
func IsUIRouteSignature(sig string) bool { return strings.HasPrefix(sig, UIRouteMethod+" ") }

// routerImport names the package a file must import for its route table to
// be read, and the framework that package is.
var routerImports = []struct {
	pkg string
	fw  Framework
}{
	{"vue-router", FrameworkVueRouter},
	{"@angular/router", FrameworkAngularRouter},
	{"react-router-dom", FrameworkReactRouter},
	{"react-router", FrameworkReactRouter},
	{"@react-navigation/", FrameworkReactNavigation},
}

// uiRouterOf returns the router a file imports, or "" when it imports none.
func uiRouterOf(src string) Framework {
	for _, ri := range routerImports {
		for _, q := range []string{`'`, `"`} {
			if strings.Contains(src, q+ri.pkg) {
				return ri.fw
			}
		}
	}
	return ""
}

// extractUIRoutes reads the client-side routes one file declares.
func extractUIRoutes(file string, src string) []Route {
	fw := uiRouterOf(src)
	if fw == "" {
		return nil
	}
	if strings.HasSuffix(file, ".vue") || strings.HasSuffix(file, ".svelte") {
		src = scriptBlocks(src)
	}
	toks := jsTokens(src)
	var out []Route
	if fw != FrameworkReactNavigation {
		out = append(out, routeTable(file, toks, fw)...)
	}
	out = append(out, jsxRoutes(file, toks, fw)...)
	return out
}

// scriptBlocks blanks everything of a single-file component except its
// <script> blocks, keeping every newline so lines still count from the file.
func scriptBlocks(src string) string {
	b := []byte(src)
	in := false
	for i := 0; i < len(b); i++ {
		if !in {
			if strings.HasPrefix(src[i:], "<script") {
				if j := strings.IndexByte(src[i:], '>'); j >= 0 {
					for k := i; k <= i+j; k++ {
						if b[k] != '\n' {
							b[k] = ' '
						}
					}
					i += j
					in = true
					continue
				}
			}
			if b[i] != '\n' {
				b[i] = ' '
			}
			continue
		}
		if strings.HasPrefix(src[i:], "</script>") {
			in = false
			i--
			continue
		}
	}
	return string(b)
}

// ---------------------------------------------------------------- tokens

type jsTok struct {
	kind byte // 'i' identifier, 's' string, 't' template, 'p' punctuation, 'n' other
	text string
	line int
}

// jsTokens splits JS/TS source into the tokens the route readers need:
// identifiers, string literals (unquoted), template literals (raw, with the
// backticks), and single punctuation characters. Comments are dropped.
func jsTokens(src string) []jsTok {
	var out []jsTok
	line := 1
	n := len(src)
	for i := 0; i < n; {
		c := src[i]
		switch {
		case c == '\n':
			line++
			i++
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case c == '/' && i+1 < n && src[i+1] == '/':
			for i < n && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && src[i+1] == '*':
			i += 2
			for i < n && !(src[i] == '*' && i+1 < n && src[i+1] == '/') {
				if src[i] == '\n' {
					line++
				}
				i++
			}
			i += 2
		case c == '\'' || c == '"':
			start, l := i+1, line
			i++
			for i < n && src[i] != c && src[i] != '\n' {
				if src[i] == '\\' {
					i++
				}
				i++
			}
			end := min(i, n)
			out = append(out, jsTok{'s', src[start:end], l})
			i++
		case c == '`':
			start, l := i, line
			i++
			for i < n && src[i] != '`' {
				if src[i] == '\\' {
					i++
				} else if src[i] == '\n' {
					line++
				}
				i++
			}
			end := min(i+1, n)
			out = append(out, jsTok{'t', src[start:end], l})
			i++
		case isIdentStart(c):
			start := i
			for i < n && isIdentPart(src[i]) {
				i++
			}
			out = append(out, jsTok{'i', src[start:i], line})
		case c >= '0' && c <= '9':
			start := i
			for i < n && (isIdentPart(src[i]) || src[i] == '.') {
				i++
			}
			out = append(out, jsTok{'n', src[start:i], line})
		default:
			out = append(out, jsTok{'p', string(c), line})
			i++
		}
	}
	return out
}

func isIdentStart(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func isIdentPart(c byte) bool { return isIdentStart(c) || c >= '0' && c <= '9' }

func (t jsTok) is(p string) bool { return t.kind == 'p' && t.text == p }

// ---------------------------------------------------------------- route tables

type uiObj struct {
	line   int
	fields map[string][2]int // key -> token range [from, to)
	parent *uiObj            // the route whose `children` array holds this one
	cur    string
	from   int
}

// routeTable reads every array of route objects in a file.
func routeTable(file string, toks []jsTok, fw Framework) []Route {
	type frame struct {
		open byte
		key  string // the object key this container is the value of
		obj  *uiObj
	}
	var stack []frame
	var objs []*uiObj
	closeField := func(o *uiObj, end int) {
		if o.cur != "" {
			o.fields[o.cur] = [2]int{o.from, end}
			o.cur = ""
		}
	}
	for i, t := range toks {
		if t.kind == 'p' {
			switch t.text {
			case "{", "[", "(":
				f := frame{open: t.text[0]}
				if len(stack) > 0 {
					top := stack[len(stack)-1]
					if top.obj != nil && top.obj.cur != "" && top.obj.from == i {
						f.key = top.obj.cur
					}
				}
				if t.text == "{" {
					f.obj = &uiObj{line: t.line, fields: map[string][2]int{}}
					// An object directly inside a route's `children` array is
					// that route's child.
					if n := len(stack); n >= 2 && stack[n-1].open == '[' && stack[n-1].key == "children" && stack[n-2].obj != nil {
						f.obj.parent = stack[n-2].obj
					}
					objs = append(objs, f.obj)
				}
				stack = append(stack, f)
				continue
			case "}", "]", ")":
				if len(stack) == 0 {
					continue
				}
				top := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if top.obj != nil {
					closeField(top.obj, i)
				}
				continue
			case ",":
				if n := len(stack); n > 0 && stack[n-1].obj != nil {
					closeField(stack[n-1].obj, i)
				}
				continue
			}
		}
		// A key: an identifier or string directly in an object, before ':'.
		if n := len(stack); n > 0 && stack[n-1].obj != nil && (t.kind == 'i' || t.kind == 's') &&
			i+1 < len(toks) && toks[i+1].is(":") {
			o := stack[n-1].obj
			if o.cur == "" {
				o.cur, o.from = t.text, i+2
			}
		}
	}

	var out []Route
	for _, o := range objs {
		if _, ok := o.fields["path"]; !ok {
			continue
		}
		handler, conf := uiTarget(file, toks, o)
		if handler == "" {
			continue
		}
		p, dyn, ok := uiFullPath(toks, o)
		if !ok {
			continue
		}
		if dyn && conf == model.ConfidenceHigh {
			conf = model.ConfidenceMedium
		}
		out = append(out, Route{Method: UIRouteMethod, Path: p, Handler: handler,
			Framework: fw, Line: o.line, Confidence: conf, Dynamic: dyn})
	}
	return out
}

// uiTarget reads what a route object shows: a component named directly
// (high), one imported lazily or a child table (medium).
func uiTarget(file string, toks []jsTok, o *uiObj) (string, model.Confidence) {
	for _, key := range []string{"component", "Component", "loadComponent", "lazy", "element", "loadChildren"} {
		r, ok := o.fields[key]
		if !ok {
			continue
		}
		val := toks[r[0]:r[1]]
		if spec := importSpec(val); spec != "" {
			prefix := UIImportPrefix
			if key == "loadChildren" {
				prefix = UIChildrenPrefix
			}
			return prefix + importTarget(file, spec), model.ConfidenceMedium
		}
		if key == "element" {
			if name := lastJSXTag(val); name != "" {
				return name, model.ConfidenceHigh
			}
			continue
		}
		if len(val) == 1 && val[0].kind == 'i' && isComponentName(val[0].text) {
			return val[0].text, model.ConfidenceHigh
		}
	}
	return "", ""
}

func isComponentName(s string) bool { return s != "" && s[0] >= 'A' && s[0] <= 'Z' }

// importSpec returns the module of the first `import('x')` in val.
func importSpec(val []jsTok) string {
	for i := 0; i+2 < len(val); i++ {
		if val[i].kind == 'i' && val[i].text == "import" && val[i+1].is("(") && val[i+2].kind == 's' {
			return val[i+2].text
		}
	}
	return ""
}

// importTarget turns a module specifier into the repository path it names,
// without its extension: relative to the importing file, or left as written
// for an alias (`@/x`), which the whole-run pass matches by suffix.
func importTarget(file, spec string) string {
	if strings.HasPrefix(spec, ".") {
		spec = path.Join(path.Dir(strings.ReplaceAll(file, `\`, "/")), spec)
	}
	return stripScriptExt(spec)
}

// stripScriptExt drops a source extension from a module path.
func stripScriptExt(p string) string {
	for _, e := range []string{".vue", ".svelte", ".tsx", ".jsx", ".ts", ".js", ".mjs"} {
		if strings.HasSuffix(p, e) {
			return strings.TrimSuffix(p, e)
		}
	}
	return p
}

// lastJSXTag returns the innermost component a JSX element value renders:
// `<Guard><Page /></Guard>` shows Page.
func lastJSXTag(val []jsTok) string {
	name := ""
	for i := 0; i+1 < len(val); i++ {
		if val[i].is("<") && val[i+1].kind == 'i' && isComponentName(val[i+1].text) {
			name = val[i+1].text
		}
	}
	return name
}

// uiFullPath joins a route's path onto its parents'. A path read from a
// constant object is spelled ${a.b} for the whole-run pass to substitute.
func uiFullPath(toks []jsTok, o *uiObj) (string, bool, bool) {
	var segs []string
	dyn := false
	for r := o; r != nil; r = r.parent {
		rg, ok := r.fields["path"]
		if !ok {
			continue
		}
		seg, d, ok := pathValue(toks[rg[0]:rg[1]])
		if !ok {
			return "", false, false
		}
		dyn = dyn || d
		segs = append([]string{seg}, segs...)
	}
	return JoinUIPath(segs...), dyn, true
}

// pathValue reads a route path: a literal, or a member chain of a constant.
func pathValue(val []jsTok) (string, bool, bool) {
	if len(val) == 1 && val[0].kind == 's' {
		return val[0].text, false, true
	}
	if len(val) == 1 && val[0].kind == 't' && !strings.Contains(val[0].text, "${") {
		return strings.Trim(val[0].text, "`"), false, true
	}
	if len(val) >= 3 && len(val)%2 == 1 {
		var parts []string
		for i, t := range val {
			if i%2 == 0 {
				if t.kind != 'i' {
					return "", false, false
				}
				parts = append(parts, t.text)
			} else if !t.is(".") {
				return "", false, false
			}
		}
		return "${" + strings.Join(parts, ".") + "}", true, true
	}
	return "", false, false
}

// JoinUIPath joins route path segments the way nested client routers do: a
// child's relative path goes under its parent's, one that starts with "/"
// stands alone. The result starts with "/" unless it is a screen name.
func JoinUIPath(segs ...string) string {
	cur := ""
	for _, s := range segs {
		switch {
		case strings.HasPrefix(s, "/"):
			cur = s
		case s == "":
		case cur == "":
			cur = s
		default:
			cur = strings.TrimSuffix(cur, "/") + "/" + s
		}
	}
	if !strings.HasPrefix(cur, "/") && !strings.HasPrefix(cur, "${") {
		cur = "/" + cur
	}
	for strings.Contains(cur, "//") {
		cur = strings.ReplaceAll(cur, "//", "/")
	}
	if len(cur) > 1 {
		cur = strings.TrimSuffix(cur, "/")
	}
	return cur
}

// ---------------------------------------------------------------- JSX routes

// jsxRoutes reads `<Route path element>` nested in `<Route>` (React Router)
// and `<Stack.Screen name component>` (React Navigation).
func jsxRoutes(file string, toks []jsTok, fw Framework) []Route {
	var out []Route
	var open []string // paths of the <Route> elements enclosing the cursor
	for i := 0; i+1 < len(toks); i++ {
		if !toks[i].is("<") {
			continue
		}
		if toks[i+1].is("/") {
			if i+2 < len(toks) && toks[i+2].text == "Route" && len(open) > 0 {
				open = open[:len(open)-1]
			}
			continue
		}
		name, j := jsxTagName(toks, i+1)
		if name == "" {
			continue
		}
		isRoute := fw == FrameworkReactRouter && name == "Route"
		isScreen := fw == FrameworkReactNavigation && strings.HasSuffix(name, ".Screen")
		if !isRoute && !isScreen {
			continue
		}
		line := toks[i].line
		attrs, end, selfClose := jsxAttrs(toks, j)
		i = end
		if isScreen {
			screen, ok := attrs["name"]
			if !ok || len(screen) != 1 || screen[0].kind != 's' {
				continue
			}
			comp := attrs["component"]
			if len(comp) == 1 && comp[0].kind == 'i' {
				out = append(out, Route{Method: UIRouteMethod, Path: screen[0].text, Handler: comp[0].text,
					Framework: fw, Line: line, Confidence: model.ConfidenceHigh})
			} else if spec := importSpec(attrs["getComponent"]); spec != "" {
				out = append(out, Route{Method: UIRouteMethod, Path: screen[0].text,
					Handler:   UIImportPrefix + importTarget(file, spec),
					Framework: fw, Line: line, Confidence: model.ConfidenceMedium})
			}
			continue
		}
		seg, dyn, ok := "", false, true
		if pv, has := attrs["path"]; has {
			seg, dyn, ok = pathValue(pv)
		}
		if !selfClose {
			open = append(open, seg)
		}
		if !ok {
			continue
		}
		handler, conf := "", model.ConfidenceHigh
		if el := attrs["element"]; len(el) > 0 {
			handler = lastJSXTag(el)
		} else if c := attrs["Component"]; len(c) == 1 && c[0].kind == 'i' {
			handler = c[0].text
		} else if spec := importSpec(attrs["lazy"]); spec != "" {
			handler, conf = UIImportPrefix+importTarget(file, spec), model.ConfidenceMedium
		}
		if handler == "" || seg == "" && attrs["index"] == nil {
			continue
		}
		parents := open
		if !selfClose {
			parents = open[:len(open)-1]
		}
		p := JoinUIPath(append(append([]string{}, parents...), seg)...)
		if dyn {
			conf = model.ConfidenceMedium
		}
		out = append(out, Route{Method: UIRouteMethod, Path: p, Handler: handler,
			Framework: fw, Line: line, Confidence: conf, Dynamic: dyn})
	}
	return out
}

// jsxTagName reads `Name` or `A.B` at toks[i], returning it and the index
// after it.
func jsxTagName(toks []jsTok, i int) (string, int) {
	if i >= len(toks) || toks[i].kind != 'i' {
		return "", i
	}
	name := toks[i].text
	i++
	for i+1 < len(toks) && toks[i].is(".") && toks[i+1].kind == 'i' {
		name += "." + toks[i+1].text
		i += 2
	}
	return name, i
}

// jsxAttrs reads a JSX element's attributes from toks[i] to its closing '>'
// or '/>': each `name="v"` or `name={...}` as its value tokens (the braces
// left out), a bare `name` as an empty, non-nil value.
func jsxAttrs(toks []jsTok, i int) (map[string][]jsTok, int, bool) {
	attrs := map[string][]jsTok{}
	for i < len(toks) {
		t := toks[i]
		switch {
		case t.is("/") && i+1 < len(toks) && toks[i+1].is(">"):
			return attrs, i + 1, true
		case t.is(">"):
			return attrs, i, false
		case t.kind == 'i':
			name := t.text
			if i+1 < len(toks) && toks[i+1].is("=") {
				if i+2 < len(toks) && toks[i+2].kind == 's' {
					attrs[name] = toks[i+2 : i+3]
					i += 3
					continue
				}
				if i+2 < len(toks) && toks[i+2].is("{") {
					depth, j := 0, i+2
					for ; j < len(toks); j++ {
						if toks[j].is("{") {
							depth++
						} else if toks[j].is("}") {
							depth--
							if depth == 0 {
								break
							}
						}
					}
					attrs[name] = toks[i+3 : min(j, len(toks))]
					i = j + 1
					continue
				}
			}
			attrs[name] = []jsTok{}
			i++
		default:
			i++
		}
	}
	return attrs, len(toks) - 1, false
}

// ---------------------------------------------------------------- helpers for the whole-run pass

// UIImport is one name a JS/TS file imports.
type UIImport struct {
	Spec    string // the module as written
	Name    string // the imported name; "default" for a default import
	Default bool
}

// UIImports reads a JS/TS file's static imports, keyed by local name:
// `import A from 'x'`, `import { b, c as d } from 'x'`, `import * as ns from 'x'`.
func UIImports(src string) map[string]UIImport {
	toks := jsTokens(src)
	out := map[string]UIImport{}
	for i := 0; i < len(toks); i++ {
		if toks[i].kind != 'i' || toks[i].text != "import" || i+1 < len(toks) && toks[i+1].is("(") {
			continue
		}
		// Find the `from 'x'` that ends this statement.
		j := i + 1
		for j < len(toks) && !(toks[j].kind == 'i' && toks[j].text == "from" && j+1 < len(toks) && toks[j+1].kind == 's') {
			if toks[j].is(";") || toks[j].kind == 's' {
				break
			}
			j++
		}
		if j+1 >= len(toks) || toks[j].text != "from" || toks[j+1].kind != 's' {
			continue
		}
		spec := toks[j+1].text
		clause := toks[i+1 : j]
		if len(clause) > 0 && clause[0].kind == 'i' && clause[0].text == "type" {
			clause = clause[1:]
		}
		inBraces := false
		for k := 0; k < len(clause); k++ {
			t := clause[k]
			switch {
			case t.is("{"):
				inBraces = true
			case t.is("}"):
				inBraces = false
			case t.is("*") && k+2 < len(clause) && clause[k+1].text == "as":
				out[clause[k+2].text] = UIImport{Spec: spec, Name: "*"}
				k += 2
			case t.kind == 'i' && inBraces:
				name, local := t.text, t.text
				if name == "type" && k+1 < len(clause) && clause[k+1].kind == 'i' {
					continue
				}
				if k+2 < len(clause) && clause[k+1].text == "as" {
					local = clause[k+2].text
					k += 2
				}
				out[local] = UIImport{Spec: spec, Name: name, Default: name == "default"}
			case t.kind == 'i' && !inBraces:
				out[t.text] = UIImport{Spec: spec, Name: "default", Default: true}
			}
		}
		i = j + 1
	}
	return out
}

// ConstMember reads the string at root.chain[0].chain[1]... in a constant
// object literal the file declares (`export const paths = { app: { x: { path:
// '/x' } } }`). It returns false when the file has no such object, a key is
// missing, or the value is not a plain string.
func ConstMember(src, root string, chain []string) (string, bool) {
	toks := jsTokens(src)
	for i := 0; i+1 < len(toks); i++ {
		if toks[i].kind != 'i' || toks[i].text != root || i == 0 {
			continue
		}
		if d := toks[i-1].text; toks[i-1].kind != 'i' || d != "const" && d != "let" && d != "var" {
			continue
		}
		// Skip a type annotation up to '='.
		j := i + 1
		for j < len(toks) && !toks[j].is("=") && !toks[j].is(";") {
			j++
		}
		if j+1 >= len(toks) || !toks[j].is("=") || !toks[j+1].is("{") {
			continue
		}
		return objectMember(toks, j+1, chain)
	}
	return "", false
}

// objectMember walks chain from the object literal opening at toks[open].
func objectMember(toks []jsTok, open int, chain []string) (string, bool) {
	if len(chain) == 0 {
		return "", false
	}
	depth := 0
	for k := open; k < len(toks); k++ {
		t := toks[k]
		switch {
		case t.is("{") || t.is("[") || t.is("("):
			depth++
		case t.is("}") || t.is("]") || t.is(")"):
			depth--
			if depth == 0 {
				return "", false
			}
		case depth == 1 && (t.kind == 'i' || t.kind == 's') && t.text == chain[0] &&
			k+2 < len(toks) && toks[k+1].is(":") && (toks[k-1].is("{") || toks[k-1].is(",")):
			v := toks[k+2]
			if len(chain) == 1 {
				if v.kind == 's' {
					return v.text, true
				}
				if v.kind == 't' && !strings.Contains(v.text, "${") {
					return strings.Trim(v.text, "`"), true
				}
				return "", false
			}
			if !v.is("{") {
				return "", false
			}
			return objectMember(toks, k+2, chain[1:])
		}
	}
	return "", false
}

// DefaultExportName returns the name a JS/TS module exports as default
// (`export default class X`, `export default function X`, `export default X;`),
// or "" when it exports none by name.
func DefaultExportName(src string) string {
	toks := jsTokens(src)
	for i := 0; i+2 < len(toks); i++ {
		if toks[i].kind != 'i' || toks[i].text != "export" || toks[i+1].text != "default" {
			continue
		}
		k := i + 2
		for k < len(toks) && toks[k].kind == 'i' && (toks[k].text == "class" || toks[k].text == "function" ||
			toks[k].text == "async" || toks[k].text == "abstract") {
			k++
		}
		if k < len(toks) && toks[k].kind == 'i' && (k+1 >= len(toks) || !toks[k+1].is("(") || k > i+2) {
			// `export default wrap(X)` exports what a call returns, not X.
			return toks[k].text
		}
		return ""
	}
	return ""
}
