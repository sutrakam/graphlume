package api

import (
	"path"
	"strings"
	"unicode"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Guards: middleware, filters, guards, hooks and interceptors, read from
// source for the route guard pass (pipeline.LinkRouteGuards).
//
// What runs before a route's handler is declared almost anywhere but on the
// route's line: in the controller (before_action, [Authorize], @UseGuards,
// $this->middleware, permission_classes, plug ... when action in), in a
// superclass, around a group of routes (pipe_through, Route::middleware()->
// group, authenticate { }, a minimal-API group), on the application
// (app.use, Filters.Add, settings defaults). The readers below say what one
// file declares and where it applies; the pass joins them to the routes.

// Guard scopes, as registry.GuardScope*.
const (
	GuardRoute      = "route"
	GuardController = "controller"
	GuardGroup      = "group"
	GuardGlobal     = "global"
	// GuardServer is a server-wide guard of one of several programs that
	// serve the same declared routes (gRPC servers registering one proto
	// service): it runs only on that program's server, so the guards of
	// different servers are not one chain.
	GuardServer = "server"
)

// GuardDecl is one declaration that makes something run before handlers.
type GuardDecl struct {
	// Name is what runs, as the declaration names it: a method, a class, a
	// function, an alias (Laravel 'auth.api'), a pipeline (:api).
	Name string
	// Qual is what Name is qualified by where the source writes one
	// (users.AuthMiddleware: "users").
	Qual string
	// Written is the declaration as written, on one line.
	Written string
	Line    int
	Scope   string
	// Class is the class a controller-level or method-level declaration
	// is in; Method the method a method-level one decorates.
	Class, Method string
	// Only and Except limit a controller-level declaration to actions.
	Only, Except []string
	// Skip removes an inherited declaration of the same Name
	// (skip_before_action, [AllowAnonymous]).
	Skip bool
	// From and To bound the lines a group-level declaration covers in its
	// file: the routes declared after it in its block. 0 means the file.
	From, To int
	// Pattern limits the declaration to routes whose path matches it
	// (Sinatra before '/p/:x', Nest forRoutes, Next.js matcher).
	Pattern string
	// Var is the router variable a group-level declaration is attached
	// to, where the framework names one (a minimal-API group).
	Var string
	// Cond is a condition the source puts on it (if: :admin?, configure
	// :production); the guard does not always run.
	Cond string
}

// ClassSpan is a class a file declares, with its superclass.
type ClassSpan struct {
	Name, Super string
	Start, End  int
}

// GuardFile is what one file declares.
type GuardFile struct {
	Classes []ClassSpan
	Decls   []GuardDecl
}

// ClassAt returns the innermost class whose span holds line.
func (g GuardFile) ClassAt(line int) (ClassSpan, bool) {
	var best ClassSpan
	found := false
	for _, c := range g.Classes {
		if c.Start <= line && line <= c.End && (!found || c.Start >= best.Start) {
			best, found = c, true
		}
	}
	return best, found
}

// Class returns the class named name.
func (g GuardFile) Class(name string) (ClassSpan, bool) {
	for _, c := range g.Classes {
		if c.Name == name {
			return c, true
		}
	}
	return ClassSpan{}, false
}

// ReadGuards reads the guard declarations of one file, by its extension.
func ReadGuards(file string, src []byte) GuardFile {
	text := string(src)
	switch strings.ToLower(path.Ext(file)) {
	case ".rb":
		return rubyGuards(text)
	case ".php":
		return phpGuards(text)
	case ".java", ".kt":
		g := javaGuards(text)
		if strings.HasSuffix(file, ".kt") {
			g.Decls = append(g.Decls, ktorGuards(text)...)
		}
		return g
	case ".cs":
		return csharpGuards(text)
	case ".ts", ".js", ".mjs", ".cjs", ".tsx", ".jsx", ".mts", ".cts":
		return jsGuards(text)
	case ".py":
		return pythonGuards(text)
	case ".ex", ".exs":
		return elixirGuards(text)
	case ".rs":
		return rustGuards(text)
	}
	return GuardFile{}
}

// ---- shared helpers ----

type lineText struct {
	lines   []string
	offsets []int
	text    string
}

func newLineText(text string) lineText {
	lines := strings.Split(text, "\n")
	off := make([]int, len(lines)+1)
	for i, l := range lines {
		off[i+1] = off[i] + len(l) + 1
	}
	return lineText{lines: lines, offsets: off, text: text}
}

// lineOf is the 1-based line of a byte offset.
func (t lineText) lineOf(off int) int {
	lo, hi := 0, len(t.offsets)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if t.offsets[mid] <= off {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo + 1
}

// braceEnd is the 1-based line of the brace that closes the first '{' at or
// after line (1-based), or the last line.
func (t lineText) braceEnd(line int) int {
	depth, opened := 0, false
	for i := line - 1; i < len(t.lines); i++ {
		s := stripStrings(t.lines[i])
		for _, c := range s {
			switch c {
			case '{':
				depth++
				opened = true
			case '}':
				depth--
				if opened && depth == 0 {
					return i + 1
				}
			}
		}
	}
	return len(t.lines)
}

// indentEnd is the 1-based line of the `end` that closes a Ruby or Elixir
// block opened at line, found by indentation: the first `end` at the
// opening line's indentation or less.
func (t lineText) indentEnd(line int) int {
	if line < 1 || line > len(t.lines) {
		return len(t.lines)
	}
	ind := indentOf(t.lines[line-1])
	for i := line; i < len(t.lines); i++ {
		l := t.lines[i]
		tr := strings.TrimSpace(l)
		if tr == "" || strings.HasPrefix(tr, "#") {
			continue
		}
		if indentOf(l) <= ind && (tr == "end" || strings.HasPrefix(tr, "end ") || strings.HasPrefix(tr, "end)")) {
			return i + 1
		}
		if indentOf(l) < ind {
			return i
		}
	}
	return len(t.lines)
}

// pyBlockEnd is the last line of the Python block whose header is at line.
func (t lineText) pyBlockEnd(line int) int {
	if line < 1 || line > len(t.lines) {
		return len(t.lines)
	}
	ind := indentOf(t.lines[line-1])
	last := line
	for i := line; i < len(t.lines); i++ {
		tr := strings.TrimSpace(t.lines[i])
		if tr == "" || strings.HasPrefix(tr, "#") {
			continue
		}
		if indentOf(t.lines[i]) <= ind {
			break
		}
		last = i + 1
	}
	return last
}

func indentOf(s string) int {
	n := 0
	for _, c := range s {
		switch c {
		case ' ':
			n++
		case '\t':
			n += 4
		default:
			return n
		}
	}
	return n
}

var stringLitRe = relazy.New("\"(?:[^\"\\\\]|\\\\.)*\"|'(?:[^'\\\\]|\\\\.)*'|`[^`]*`")

func stripStrings(s string) string {
	if !strings.ContainsAny(s, "\"'`") {
		return s
	}
	return stringLitRe.ReplaceAllString(s, `""`)
}

// unquote strips one layer of quotes, a Ruby/Elixir symbol colon and a PHP
// ::class suffix.
func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '\'' || s[0] == '"' || s[0] == '`') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	s = strings.TrimPrefix(s, ":")
	s = strings.TrimSuffix(s, "::class")
	return s
}

// lastName is the last segment of a dotted, ::-qualified or \-qualified name,
// without a call's arguments: users.AuthMiddleware(true) -> AuthMiddleware.
func lastName(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "new ")
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "(<{"); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSuffix(s, "!")
	for _, sep := range []string{"::", "\\", ".", "/"} {
		if i := strings.LastIndex(s, sep); i >= 0 {
			s = s[i+len(sep):]
		}
	}
	return strings.TrimSpace(s)
}

// qualOf is the segment before the last of a qualified name: users.Auth -> users.
func qualOf(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "(<{"); i >= 0 {
		s = s[:i]
	}
	i := strings.LastIndex(s, ".")
	if i < 0 {
		return ""
	}
	q := s[:i]
	if j := strings.LastIndex(q, "."); j >= 0 {
		q = q[j+1:]
	}
	return q
}

var listItemRe = relazy.New(`:?["']?([\w!?.\\:]+)["']?`)

// symbolList reads a Ruby/Elixir/PHP list: [:index, :show], %i[a b], ['a', 'b'].
func symbolList(s string) []string {
	s = strings.TrimSpace(s)
	if strings.ContainsAny(s, `'"`) {
		// Quoted items may hold commas: 'throttle:60,1'.
		var out []string
		for _, m := range quotedRe.FindAllStringSubmatch(s, -1) {
			out = append(out, m[1])
		}
		return out
	}
	s = strings.TrimPrefix(s, "%i")
	s = strings.TrimPrefix(s, "%w")
	s = strings.Trim(s, "[]() ")
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' }) {
		if m := listItemRe.FindStringSubmatch(f); m != nil {
			out = append(out, m[1])
		}
	}
	return out
}

func written(lines []string, from, to int) string {
	if from < 1 {
		return ""
	}
	to = min(max(to, from), len(lines))
	return oneLine(strings.Join(lines[from-1:to], " "))
}

// ---- Ruby: Rails controllers, Sinatra ----

var (
	rbClass       = relazy.New(`^\s*class\s+([\w:]+)\s*(?:<\s*([\w:]+))?`)
	rbFilter      = relazy.New(`^\s*(prepend_before_action|before_action|before_filter|around_action|append_before_action|skip_before_action|skip_before_filter)\s*\(?\s*(.*)$`)
	rbOption      = relazy.New(`\b(only|except|if|unless)\s*:\s*(\[[^\]]*\]|%i\[[^\]]*\]|%w\[[^\]]*\]|:[\w!?]+|"[^"]*"|'[^']*'|->\s*\{[^}]*\}|proc\s*\{[^}]*\})`)
	rbSinatraBef  = relazy.New(`^\s*before\s*(?:\(?\s*(?:'([^']*)'|"([^"]*)"))?\s*\)?\s*(?:do\b|\{)`)
	rbConfigure   = relazy.New(`^\s*configure\s+(.+?)\s+do\b`)
	rbRackUse     = relazy.New(`^\s*use\s+([\w:]+)`)
	rbFilterNames = relazy.New(`(?:^|,)\s*:([\w!?]+)`)
)

func rubyGuards(text string) GuardFile {
	t := newLineText(text)
	var g GuardFile
	type open struct {
		cls ClassSpan
	}
	var classes []open
	configure := ""
	configureEnd := 0
	for i, l := range t.lines {
		n := i + 1
		if configureEnd > 0 && n > configureEnd {
			configure, configureEnd = "", 0
		}
		for len(classes) > 0 && n > classes[len(classes)-1].cls.End {
			classes = classes[:len(classes)-1]
		}
		if m := rbClass.FindStringSubmatch(l); m != nil {
			c := ClassSpan{Name: lastName(m[1]), Super: lastName(m[2]), Start: n, End: t.indentEnd(n)}
			g.Classes = append(g.Classes, c)
			classes = append(classes, open{c})
			continue
		}
		if m := rbConfigure.FindStringSubmatch(l); m != nil {
			configure, configureEnd = "configure "+strings.TrimSpace(m[1]), t.indentEnd(n)
			continue
		}
		if m := rbFilter.FindStringSubmatch(l); m != nil && len(classes) > 0 {
			rest := m[2]
			opts := map[string]string{}
			for _, o := range rbOption.FindAllStringSubmatch(rest, -1) {
				opts[o[1]] = o[2]
			}
			if i := strings.Index(rest, ":"); i >= 0 {
				_ = i
			}
			head := rest
			if j := rbOption.FindStringIndex(rest); j != nil {
				head = rest[:j[0]]
			}
			cond := ""
			if v, ok := opts["if"]; ok {
				cond = "if: " + v
			}
			if v, ok := opts["unless"]; ok {
				cond = "unless: " + v
			}
			for _, nm := range rbFilterNames.FindAllStringSubmatch(","+head, -1) {
				g.Decls = append(g.Decls, GuardDecl{
					Name: nm[1], Written: oneLine(l), Line: n, Scope: GuardController,
					Class: classes[len(classes)-1].cls.Name,
					Only:  symbolList(opts["only"]), Except: symbolList(opts["except"]),
					Skip: strings.HasPrefix(m[1], "skip_"), Cond: cond,
				})
			}
			continue
		}
		if len(classes) == 0 || classes[0].cls.Super == "Base" || strings.HasSuffix(classes[0].cls.Super, "Base") {
			if m := rbSinatraBef.FindStringSubmatch(l); m != nil && !strings.HasPrefix(strings.TrimSpace(l), "before_") {
				pat := m[1] + m[2]
				d := GuardDecl{Name: "before " + strings.TrimSpace(gdFirst(quoteIf(pat), "filter")), Written: oneLine(l),
					Line: n, Scope: GuardGlobal, Pattern: pat, Cond: configure}
				if pat != "" {
					d.Scope = GuardRoute
				}
				g.Decls = append(g.Decls, d)
				continue
			}
			if m := rbRackUse.FindStringSubmatch(l); m != nil && len(classes) == 0 {
				g.Decls = append(g.Decls, GuardDecl{Name: lastName(m[1]), Qual: m[1], Written: oneLine(l), Line: n,
					Scope: GuardGlobal, Cond: configure})
			}
		}
	}
	return g
}

func quoteIf(s string) string {
	if s == "" {
		return ""
	}
	return "'" + s + "'"
}

func gdFirst(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// ---- PHP: Laravel, Symfony ----

var (
	phpClass         = relazy.New(`^\s*(?:(?:abstract|final|readonly)\s+)*class\s+(\w+)(?:\s+extends\s+([\w\\]+))?`)
	phpCtrlMw        = relazy.New(`\$this\s*->\s*middleware\s*\(\s*(\[[^\]]*\]|'[^']*'|"[^"]*")\s*(?:,\s*\[[^\]]*\])?\s*\)((?:\s*->\s*(?:only|except)\s*\(\s*(?:\[[^\]]*\]|'[^']*'|"[^"]*")\s*\))*)`)
	phpOnlyExcept    = relazy.New(`->\s*(only|except)\s*\(\s*(\[[^\]]*\]|'[^']*'|"[^"]*")\s*\)`)
	phpAttrGuard     = relazy.New(`#\[\s*(IsGranted|Security|IsCsrfTokenValid)\s*\((.*)\)\s*\]`)
	phpFunc          = relazy.New(`^\s*(?:(?:public|protected|private|static|final|abstract)\s+)*function\s+(\w+)\s*\(`)
	phpRouteMwGroup  = relazy.New(`Route\s*::\s*(?:middleware\s*\(\s*(\[[^\]]*\]|'[^']*'|"[^"]*")\s*\)(?:\s*->\s*\w+\s*\([^)]*\))*\s*->\s*group\s*\(|group\s*\(\s*\[(.*?)'middleware'\s*=>\s*(\[[^\]]*\]|'[^']*'|"[^"]*"))`)
	phpRouteMwChain  = relazy.New(`->\s*middleware\s*\(\s*(\[[^\]]*\]|'[^']*'|"[^"]*")\s*\)`)
	phpRouteVerb     = relazy.New(`Route\s*::\s*(get|post|put|patch|delete|options|any|match|resource|apiResource)\s*\(`)
	phpProviderGroup = relazy.New(`->\s*middleware\s*\(\s*(\[[^\]]*\]|'[^']*'|"[^"]*")\s*\)(?:\s*->\s*\w+\s*\([^)]*\))*\s*->\s*group\s*\(\s*base_path\s*\(\s*'([^']+)'\s*\)`)
)

func phpGuards(text string) GuardFile {
	t := newLineText(text)
	var g GuardFile
	var cls *ClassSpan
	var pendingAttrs []GuardDecl
	for i, l := range t.lines {
		n := i + 1
		if cls != nil && n > cls.End {
			cls = nil
		}
		tr := strings.TrimSpace(l)
		if m := phpAttrGuard.FindStringSubmatch(tr); m != nil {
			pendingAttrs = append(pendingAttrs, GuardDecl{Name: m[1], Written: oneLine(tr), Line: n})
			continue
		}
		if m := phpClass.FindStringSubmatch(l); m != nil {
			c := ClassSpan{Name: m[1], Super: lastName(m[2]), Start: n, End: t.braceEnd(n)}
			g.Classes = append(g.Classes, c)
			cls = &g.Classes[len(g.Classes)-1]
			for _, a := range pendingAttrs {
				a.Scope, a.Class = GuardController, c.Name
				g.Decls = append(g.Decls, a)
			}
			pendingAttrs = nil
			continue
		}
		if m := phpFunc.FindStringSubmatch(l); m != nil {
			if cls != nil {
				for _, a := range pendingAttrs {
					a.Scope, a.Class, a.Method = GuardRoute, cls.Name, m[1]
					g.Decls = append(g.Decls, a)
				}
			}
			pendingAttrs = nil
			continue
		}
		if strings.HasPrefix(tr, "#[") || strings.HasPrefix(tr, "*") || strings.HasPrefix(tr, "/") || tr == "" {
			continue
		}
		pendingAttrs = nil
		if cls != nil {
			if m := phpCtrlMw.FindStringSubmatch(l); m != nil {
				var only, except []string
				for _, o := range phpOnlyExcept.FindAllStringSubmatch(m[2], -1) {
					if o[1] == "only" {
						only = symbolList(o[2])
					} else {
						except = symbolList(o[2])
					}
				}
				for _, nm := range symbolList(m[1]) {
					g.Decls = append(g.Decls, GuardDecl{Name: nm, Written: oneLine(tr), Line: n, Scope: GuardController,
						Class: cls.Name, Only: only, Except: except})
				}
				continue
			}
		}
		if m := phpProviderGroup.FindStringSubmatch(l + " " + nextLines(t.lines, i, 3)); m != nil && strings.Contains(l, "middleware") {
			for _, nm := range symbolList(m[1]) {
				g.Decls = append(g.Decls, GuardDecl{Name: nm, Written: oneLine(tr), Line: n, Scope: GuardGroup,
					Pattern: "file:" + m[2]})
			}
			continue
		}
		if m := phpRouteMwGroup.FindStringSubmatch(l); m != nil {
			list := m[1]
			if list == "" {
				list = m[3]
			}
			end := t.braceEnd(n)
			for _, nm := range symbolList(list) {
				g.Decls = append(g.Decls, GuardDecl{Name: nm, Written: oneLine(tr), Line: n, Scope: GuardGroup, From: n, To: end})
			}
			continue
		}
		if phpRouteVerb.MatchString(l) {
			stmt := l + " " + nextLines(t.lines, i, 3)
			if j := strings.Index(stmt, ";"); j >= 0 {
				stmt = stmt[:j]
			}
			for _, m := range phpRouteMwChain.FindAllStringSubmatch(stmt, -1) {
				for _, nm := range symbolList(m[1]) {
					g.Decls = append(g.Decls, GuardDecl{Name: nm, Written: oneLine(tr), Line: n, Scope: GuardRoute, From: n, To: n})
				}
			}
		}
	}
	return g
}

func nextLines(lines []string, i, n int) string {
	return strings.Join(lines[min(i+1, len(lines)):min(i+1+n, len(lines))], " ")
}

// LaravelKernel is what app/Http/Kernel.php (or bootstrap/app.php) says
// about middleware names: the global stack, the groups and the aliases.
type LaravelKernel struct {
	Global  []GuardDecl
	Groups  map[string][]GuardDecl
	Aliases map[string]string // alias -> class name
}

var (
	phpKernelProp = relazy.New(`(?:protected|public|private)\s+\$(middleware|middlewareGroups|routeMiddleware|middlewareAliases)\s*=\s*\[`)
	phpGroupKey   = relazy.New(`^\s*'([\w.:-]+)'\s*=>\s*\[`)
	phpAliasLine  = relazy.New(`^\s*'([\w.:-]+)'\s*=>\s*\\?([\w\\]+)::class`)
	phpClassItem  = relazy.New(`^\s*\\?([\w\\]+)::class`)
	phpStrItem    = relazy.New(`^\s*'([\w.:,-]+)'\s*,?`)
)

// ReadLaravelKernel reads a Laravel HTTP kernel.
func ReadLaravelKernel(text string) LaravelKernel {
	k := LaravelKernel{Groups: map[string][]GuardDecl{}, Aliases: map[string]string{}}
	t := newLineText(text)
	prop, group := "", ""
	depth := 0
	for i, l := range t.lines {
		n := i + 1
		tr := strings.TrimSpace(l)
		if strings.HasPrefix(tr, "//") || strings.HasPrefix(tr, "*") || strings.HasPrefix(tr, "/*") {
			continue
		}
		if m := phpKernelProp.FindStringSubmatch(l); m != nil {
			prop, group, depth = m[1], "", 1
			continue
		}
		if prop == "" {
			continue
		}
		if prop == "middlewareGroups" {
			if m := phpGroupKey.FindStringSubmatch(l); m != nil && depth == 1 {
				group = m[1]
				depth++
				continue
			}
		}
		if m := phpAliasLine.FindStringSubmatch(l); m != nil && (prop == "routeMiddleware" || prop == "middlewareAliases") {
			k.Aliases[m[1]] = lastName(m[2])
		} else if m := phpClassItem.FindStringSubmatch(l); m != nil {
			d := GuardDecl{Name: lastName(m[1]), Qual: m[1], Written: oneLine(tr), Line: n, Scope: GuardGlobal}
			if prop == "middleware" {
				k.Global = append(k.Global, d)
			} else if prop == "middlewareGroups" && group != "" {
				d.Scope = GuardGroup
				k.Groups[group] = append(k.Groups[group], d)
			}
		} else if m := phpStrItem.FindStringSubmatch(l); m != nil && prop == "middlewareGroups" && group != "" {
			k.Groups[group] = append(k.Groups[group], GuardDecl{Name: m[1], Written: oneLine(tr), Line: n, Scope: GuardGroup})
		}
		depth += strings.Count(stripStrings(l), "[") - strings.Count(stripStrings(l), "]")
		if depth <= 1 {
			group = ""
		}
		if depth <= 0 {
			prop = ""
		}
	}
	return k
}

// ---- Java and Kotlin: Spring ----

var (
	jvClass       = relazy.New(`^\s*(?:(?:public|protected|private|abstract|final|static|open|data|sealed|internal)\s+)*class\s+(\w+)(?:<[^>]*>)?(?:\s*\([^)]*\))?(?:\s+extends\s+(\w+)|\s*:\s*(\w+))?`)
	jvGuardAnno   = relazy.New(`^\s*@(PreAuthorize|PostAuthorize|Secured|RolesAllowed|PermitAll|DenyAll)\b(.*)$`)
	jvModelAttr   = relazy.New(`^\s*@(ModelAttribute|InitBinder)\b`)
	jvMethod      = relazy.New(`^\s*(?:(?:public|protected|private|static|final|synchronized|abstract|override|suspend|open)\s+)*(?:fun\s+(\w+)\s*\(|(?:[\w<>\[\],.?]+\s+)+(\w+)\s*\()`)
	jvAddInterc   = relazy.New(`\.\s*addInterceptor\s*\(`)
	jvPathPattern = relazy.New(`^\s*\.\s*addPathPatterns\s*\(\s*"([^"]+)"`)
	jvLocalNew    = relazy.New(`\b(\w+)\s+(\w+)\s*=\s*new\s+(\w+)\s*\(`)
	ktAuthBlock   = relazy.New(`\bauthenticate\s*\(([^)]*)\)\s*\{`)
	ktInstall     = relazy.New(`^\s*install\s*\(\s*([\w.]+)\s*\)`)
	ktApplication = relazy.New(`fun\s+Application\.\w+\s*\(`)
)

func javaGuards(text string) GuardFile {
	t := newLineText(text)
	var g GuardFile
	var stack []ClassSpan
	var pending []GuardDecl
	pendingModel := false
	for i, l := range t.lines {
		n := i + 1
		for len(stack) > 0 && n > stack[len(stack)-1].End {
			stack = stack[:len(stack)-1]
		}
		tr := strings.TrimSpace(l)
		if m := jvGuardAnno.FindStringSubmatch(tr); m != nil {
			pending = append(pending, GuardDecl{Name: "@" + m[1], Written: oneLine(tr), Line: n})
			continue
		}
		if jvModelAttr.MatchString(tr) {
			pendingModel = true
			continue
		}
		if m := jvClass.FindStringSubmatch(l); m != nil && !strings.Contains(tr, "class.") {
			c := ClassSpan{Name: m[1], Super: gdFirst(m[2], m[3]), Start: n, End: t.braceEnd(n)}
			g.Classes = append(g.Classes, c)
			stack = append(stack, c)
			for _, d := range pending {
				d.Scope, d.Class = GuardController, c.Name
				g.Decls = append(g.Decls, d)
			}
			pending, pendingModel = nil, false
			continue
		}
		if strings.HasPrefix(tr, "@") || tr == "" || strings.HasPrefix(tr, "//") || strings.HasPrefix(tr, "*") || strings.HasPrefix(tr, "/*") {
			continue
		}
		if m := jvMethod.FindStringSubmatch(l); m != nil && len(stack) > 0 {
			name := gdFirst(m[1], m[2])
			cls := stack[len(stack)-1].Name
			for _, d := range pending {
				d.Scope, d.Class, d.Method = GuardRoute, cls, name
				g.Decls = append(g.Decls, d)
			}
			if pendingModel {
				// Spring calls a controller's @ModelAttribute and
				// @InitBinder methods before each of its handlers.
				g.Decls = append(g.Decls, GuardDecl{Name: name, Written: oneLine(t.lines[i-1]) + " " + oneLine(tr), Line: n,
					Scope: GuardController, Class: cls})
			}
		}
		pending, pendingModel = nil, false
		if loc := jvAddInterc.FindStringIndex(l); loc != nil {
			args, end := SplitCallArgs(t.text, t.offsets[i]+loc[1]-1)
			if len(args) == 0 {
				continue
			}
			arg := args[0]
			pattern := ""
			if end > 0 {
				if pm := jvPathPattern.FindStringSubmatch(t.text[end:min(len(t.text), end+200)]); pm != nil {
					pattern = pm[1]
				}
			}
			name := lastName(arg)
			if !strings.HasPrefix(strings.TrimSpace(arg), "new ") {
				// registry.addInterceptor(interceptor): the local's class.
				for j := i; j >= 0 && j > i-15; j-- {
					if lm := jvLocalNew.FindStringSubmatch(t.lines[j]); lm != nil && lm[2] == strings.TrimSpace(arg) {
						name = lm[3]
						break
					}
				}
			}
			g.Decls = append(g.Decls, GuardDecl{Name: name, Written: oneLine(tr), Line: n, Scope: GuardGlobal, Pattern: pattern})
		}
	}
	return g
}

// ktorGuards reads Ktor's authenticate { } blocks (the routes inside them)
// and the plugins an Application module installs.
func ktorGuards(text string) []GuardDecl {
	t := newLineText(text)
	var out []GuardDecl
	inApp, appEnd := false, 0
	for i, l := range t.lines {
		n := i + 1
		if inApp && n > appEnd {
			inApp = false
		}
		if ktApplication.MatchString(l) {
			inApp, appEnd = true, t.braceEnd(n)
		}
		if m := ktAuthBlock.FindStringSubmatch(l); m != nil {
			out = append(out, GuardDecl{Name: "authenticate", Written: oneLine("authenticate(" + m[1] + ")"), Line: n,
				Scope: GuardGroup, From: n, To: t.braceEnd(n)})
		}
		if m := ktInstall.FindStringSubmatch(l); m != nil && inApp {
			out = append(out, GuardDecl{Name: lastName(m[1]), Written: oneLine(strings.TrimSpace(l)), Line: n, Scope: GuardGlobal})
		}
	}
	return out
}

// ---- C#: ASP.NET Core MVC, minimal APIs ----

var (
	csClass      = relazy.New(`^\s*(?:(?:public|internal|private|protected|sealed|abstract|static|partial)\s+)*class\s+(\w+)(?:<[^>]*>)?\s*(?:\([^)]*\)?)?\s*(?::\s*([\w.]+))?`)
	csAttr       = relazy.New(`\[\s*([^\]]+)\]`)
	csMethod     = relazy.New(`^\s*(?:(?:public|internal|private|protected|static|async|virtual|override|sealed)\s+)+[\w<>\[\],.?\s]+?\s+(\w+)\s*\(`)
	csFilterAdd  = relazy.New(`\bFilters\s*\.\s*Add(?:Service)?\s*(?:<\s*([\w.]+)\s*>\s*\(|\(\s*(?:new\s+([\w.]+)|typeof\s*\(\s*([\w.]+)\s*\)))`)
	csUseMw      = relazy.New(`\b\w+\s*\.\s*(UseMiddleware\s*<\s*([\w.]+)\s*>|UseAuthentication|UseAuthorization|UseCors|UseRateLimiter|UseExceptionHandler)\s*\(`)
	csGroupVar   = relazy.New(`\b(?:var\s+)?(\w+)\s*=\s*(\w+)\s*\.\s*MapGroup\s*\(`)
	csGroupCall  = relazy.New(`^\s*(\w+)\s*\.\s*(Require\w*|AllowAnonymous|AddEndpointFilter\w*|With\w*Validation|DisableAntiforgery)\s*(?:<\s*([\w.]+)\s*>)?\s*\(`)
	csChainGuard = relazy.New(`\.\s*(Require\w*|AllowAnonymous|AddEndpointFilter\w*|With\w*Validation)\s*(?:<\s*([\w.]+)\s*>)?\s*\(`)
	csMapCall    = relazy.New(`\b(\w+)\s*\.\s*Map(?:Get|Post|Put|Delete|Patch|Methods)\s*\(`)
)

// csGuardAttr reports whether an attribute makes something run before an
// action, and the name it runs under.
func csGuardAttr(a string) (name string, skip, ok bool) {
	head := strings.TrimSpace(a)
	if i := strings.Index(head, "("); i >= 0 {
		head = head[:i]
	}
	head = strings.TrimSuffix(strings.TrimSpace(head), "Attribute")
	switch head {
	case "Authorize":
		return "Authorize", false, true
	case "AllowAnonymous":
		return "Authorize", true, true
	case "ServiceFilter", "TypeFilter":
		if m := csTypeof.FindStringSubmatch(a); m != nil {
			return lastName(m[1]), false, true
		}
	}
	if strings.HasSuffix(head, "Filter") && !strings.Contains(head, " ") {
		return head, false, true
	}
	return "", false, false
}

func csharpGuards(text string) GuardFile {
	t := newLineText(text)
	var g GuardFile
	var stack []ClassSpan
	var pending []GuardDecl
	groups := map[string]bool{}
	for i, l := range t.lines {
		n := i + 1
		for len(stack) > 0 && n > stack[len(stack)-1].End {
			stack = stack[:len(stack)-1]
		}
		tr := strings.TrimSpace(l)
		if strings.HasPrefix(tr, "//") {
			continue
		}
		if strings.HasPrefix(tr, "[") && !strings.Contains(tr, "=") || strings.HasPrefix(tr, "[") && strings.HasSuffix(tr, "]") {
			for _, am := range csAttr.FindAllStringSubmatch(tr, -1) {
				for _, a := range splitTop(am[1]) {
					if name, skip, ok := csGuardAttr(a); ok {
						pending = append(pending, GuardDecl{Name: name, Written: "[" + oneLine(a) + "]", Line: n, Skip: skip})
					}
				}
			}
			continue
		}
		if m := csClass.FindStringSubmatch(l); m != nil {
			c := ClassSpan{Name: m[1], Super: lastName(m[2]), Start: n, End: t.braceEnd(n)}
			g.Classes = append(g.Classes, c)
			stack = append(stack, c)
			for _, d := range pending {
				d.Scope, d.Class = GuardController, c.Name
				g.Decls = append(g.Decls, d)
			}
			pending = nil
			continue
		}
		if m := csMethod.FindStringSubmatch(l); m != nil && len(stack) > 0 && len(pending) > 0 {
			for _, d := range pending {
				d.Scope, d.Class, d.Method = GuardRoute, stack[len(stack)-1].Name, m[1]
				g.Decls = append(g.Decls, d)
			}
		}
		if tr != "" {
			pending = nil
		}
		if m := csFilterAdd.FindStringSubmatch(l); m != nil {
			g.Decls = append(g.Decls, GuardDecl{Name: lastName(gdFirst(m[1], m[2], m[3])), Written: oneLine(tr), Line: n, Scope: GuardGlobal})
		}
		if m := csUseMw.FindStringSubmatch(l); m != nil {
			name := m[2]
			if name == "" {
				name = m[1]
			}
			g.Decls = append(g.Decls, GuardDecl{Name: lastName(name), Written: oneLine(tr), Line: n, Scope: GuardGlobal})
		}
		if m := csGroupVar.FindStringSubmatch(l); m != nil {
			groups[m[1]] = true
			// A group made from another group carries that group's guards.
			if groups[m[2]] {
				g.Decls = append(g.Decls, GuardDecl{Name: "group " + m[2], Var: m[1], Written: oneLine(tr), Line: n, Scope: GuardGroup, Pattern: "inherit:" + m[2]})
			}
			if rest := l[strings.Index(l, "MapGroup"):]; csChainGuard.MatchString(rest) {
				for _, cm := range csChainGuard.FindAllStringSubmatch(rest, -1) {
					g.Decls = append(g.Decls, GuardDecl{Name: gdFirst(lastName(cm[2]), cm[1]), Var: m[1], Written: oneLine(tr), Line: n,
						Scope: GuardGroup, Skip: cm[1] == "AllowAnonymous"})
				}
			}
			continue
		}
		if m := csGroupCall.FindStringSubmatch(l); m != nil && groups[m[1]] {
			g.Decls = append(g.Decls, GuardDecl{Name: gdFirst(lastName(m[3]), m[2]), Var: m[1], Written: oneLine(tr), Line: n,
				Scope: GuardGroup, Skip: m[2] == "AllowAnonymous"})
			continue
		}
		if m := csMapCall.FindStringSubmatch(l); m != nil {
			// .RequireAuthorization() chained on the route itself, on
			// this line or the lines that end the statement.
			stmt := l
			for j := i + 1; j < len(t.lines) && j < i+40 && !strings.HasSuffix(strings.TrimSpace(stmt), ";"); j++ {
				stmt += "\n" + t.lines[j]
			}
			tail := stmt
			if k := strings.LastIndex(stmt, "})"); k >= 0 {
				tail = stmt[k:]
			}
			for _, cm := range csChainGuard.FindAllStringSubmatch(tail, -1) {
				g.Decls = append(g.Decls, GuardDecl{Name: gdFirst(lastName(cm[2]), cm[1]), Written: oneLine(cm[0]), Line: n,
					Scope: GuardRoute, From: n, To: n, Skip: cm[1] == "AllowAnonymous"})
			}
		}
	}
	return g
}

// splitTop splits on commas outside parentheses.
func splitTop(s string) []string {
	var out []string
	depth, start := 0, 0
	for i, c := range s {
		switch c {
		case '(', '[', '{', '<':
			depth++
		case ')', ']', '}', '>':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	return append(out, strings.TrimSpace(s[start:]))
}

// CSharpRouteVar is the variable a minimal-API route at line is mapped on.
func CSharpRouteVar(line string) string {
	if m := csMapCall.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	return ""
}

// ---- JavaScript and TypeScript: NestJS, Express, Koa, Fastify ----

var (
	jsClass      = relazy.New(`^\s*(?:export\s+)?(?:default\s+)?(?:abstract\s+)?class\s+(\w+)(?:\s+extends\s+([\w.]+))?`)
	jsNestDeco   = relazy.New(`^\s*@(UseGuards|UseInterceptors|UsePipes|UseFilters)\s*\(`)
	gdJSMethod   = relazy.New(`^\s*(?:(?:public|private|protected|static|async|readonly)\s+)*(\w+)\s*\(`)
	jsApply      = relazy.New(`\.\s*apply\s*\(`)
	jsForRoutes  = relazy.New(`\.\s*forRoutes\s*\(`)
	jsAddHook    = relazy.New(`\b(\w+)\s*\.\s*addHook\s*\(\s*['"](onRequest|preParsing|preValidation|preHandler)['"]\s*,`)
	jsRouteOpt   = relazy.New(`^\s*(onRequest|preParsing|preValidation|preHandler)\s*:\s*(.+?),?\s*$`)
	jsPluginFn   = relazy.New(`(?:async\s+)?function\s+\w*\s*\(\s*(\w+)\s*(?:,\s*\w+\s*)?(?:,\s*\w+\s*)?\)\s*\{|(?:async\s*)?\(\s*(\w+)\s*(?:,\s*\w+\s*)*\)\s*=>\s*\{`)
	jsGlobalNest = relazy.New(`\.\s*(useGlobalGuards|useGlobalInterceptors|useGlobalPipes|useGlobalFilters)\s*\(`)
)

func jsGuards(text string) GuardFile {
	t := newLineText(text)
	var g GuardFile
	var stack []ClassSpan
	var pending []GuardDecl
	for i, l := range t.lines {
		n := i + 1
		for len(stack) > 0 && n > stack[len(stack)-1].End {
			stack = stack[:len(stack)-1]
		}
		tr := strings.TrimSpace(l)
		if m := jsNestDeco.FindStringSubmatchIndex(l); m != nil {
			args, _ := SplitCallArgs(t.text, t.offsets[i]+m[1]-1)
			for _, a := range args {
				pending = append(pending, GuardDecl{Name: lastName(a), Written: oneLine(tr), Line: n})
			}
			continue
		}
		if m := jsClass.FindStringSubmatch(l); m != nil {
			c := ClassSpan{Name: m[1], Super: lastName(m[2]), Start: n, End: t.braceEnd(n)}
			g.Classes = append(g.Classes, c)
			stack = append(stack, c)
			for _, d := range pending {
				d.Scope, d.Class = GuardController, c.Name
				g.Decls = append(g.Decls, d)
			}
			pending = nil
			continue
		}
		if strings.HasPrefix(tr, "@") || tr == "" || strings.HasPrefix(tr, "//") {
			continue
		}
		if len(pending) > 0 && len(stack) > 0 {
			if m := gdJSMethod.FindStringSubmatch(l); m != nil && !jsKeywords[m[1]] {
				for _, d := range pending {
					d.Scope, d.Class, d.Method = GuardRoute, stack[len(stack)-1].Name, m[1]
					g.Decls = append(g.Decls, d)
				}
			}
		}
		pending = nil
		// consumer.apply(A, B).forRoutes(...)
		if m := jsApply.FindStringIndex(l); m != nil && (strings.Contains(t.text[t.offsets[i]:min(len(t.text), t.offsets[i]+2000)], "forRoutes")) {
			args, end := SplitCallArgs(t.text, t.offsets[i]+m[1]-1)
			if end > 0 {
				rest := t.text[end:min(len(t.text), end+4000)]
				fr := jsForRoutes.FindStringIndex(rest)
				if fr != nil && strings.TrimSpace(rest[:fr[0]]) == "" || fr != nil && strings.HasPrefix(strings.TrimSpace(rest[:fr[0]]), ".exclude") {
					targets, _ := SplitCallArgs(rest, fr[1]-1)
					for _, a := range args {
						for _, tg := range targets {
							g.Decls = append(g.Decls, GuardDecl{Name: lastName(a), Written: "consumer.apply(" + oneLine(a) + ").forRoutes(" + oneLine(tg) + ")",
								Line: n, Scope: GuardGroup, Pattern: nestTarget(tg)})
						}
					}
				}
			}
		}
		if m := jsGlobalNest.FindStringSubmatchIndex(l); m != nil {
			args, _ := SplitCallArgs(t.text, t.offsets[i]+m[1]-1)
			for _, a := range args {
				g.Decls = append(g.Decls, GuardDecl{Name: lastName(a), Written: oneLine(tr), Line: n, Scope: GuardGlobal})
			}
		}
		// Fastify: addHook in a plugin covers the routes of that plugin.
		if m := jsAddHook.FindStringSubmatchIndex(l); m != nil {
			open := strings.Index(l[m[0]:], "(") + m[0]
			args, _ := SplitCallArgs(t.text, t.offsets[i]+open)
			from, to := 1, len(t.lines)
			for j := i; j >= 0; j-- {
				if pm := jsPluginFn.FindStringSubmatch(t.lines[j]); pm != nil && gdFirst(pm[1], pm[2]) == l[m[2]:m[3]] {
					from, to = j+1, t.braceEnd(j+1)
					break
				}
			}
			if len(args) >= 2 {
				g.Decls = append(g.Decls, GuardDecl{Name: lastName(args[1]), Written: oneLine(tr), Line: n, Scope: GuardGroup,
					From: n, To: to, Var: "fastify"})
				_ = from
			}
		}
		if m := jsRouteOpt.FindStringSubmatch(l); m != nil {
			for _, a := range splitTop(strings.Trim(m[2], "[] ")) {
				if a = strings.TrimSpace(a); a != "" && !strings.Contains(a, "=>") && !strings.HasPrefix(a, "function") {
					g.Decls = append(g.Decls, GuardDecl{Name: lastName(a), Written: oneLine(tr), Line: n, Scope: GuardRoute, Var: "option"})
				}
			}
		}
	}
	return g
}

var nestPathRe = relazy.New(`path\s*:\s*['"]([^'"]+)['"]`)
var nestMethodRe = relazy.New(`method\s*:\s*RequestMethod\.(\w+)`)

// nestTarget is a forRoutes argument as a pattern: "path:METHOD /p",
// "class:Name", or "path:ANY /p".
func nestTarget(a string) string {
	a = strings.TrimSpace(a)
	if m := nestPathRe.FindStringSubmatch(a); m != nil {
		method := "ANY"
		if mm := nestMethodRe.FindStringSubmatch(a); mm != nil && mm[1] != "ALL" {
			method = strings.ToUpper(mm[1])
		}
		return "path:" + method + " " + m[1]
	}
	if u := unquote(a); u != a {
		return "path:ANY " + u
	}
	return "class:" + lastName(a)
}

// ---- Python: Flask, Django, DRF ----

var (
	pyClass      = relazy.New(`^(\s*)class\s+(\w+)\s*(?:\(([^)]*)\)?)?\s*:?`)
	pyDecorator  = relazy.New(`^\s*@([\w.]+)(\s*\(.*)?$`)
	gdPyDef      = relazy.New(`^\s*(?:async\s+)?def\s+(\w+)\s*\(`)
	pyClassAttr  = relazy.New(`^\s+(permission_classes|authentication_classes|throttle_classes)\s*=\s*(.+)$`)
	pyBeforeReq  = relazy.New(`^\s*@(\w+)\s*\.\s*(before_request|before_app_request)\b|^\s*(\w+)\s*\.\s*(before_request|before_app_request)\s*\(\s*(\w+)\s*\)`)
	pyRouteDeco  = relazy.New(`\.\s*(route|get|post|put|patch|delete|head|options|websocket|api_route|add_url_rule)\s*$`)
	pyDecoGuards = relazy.New(`^\s*@(permission_classes|authentication_classes)\s*\(\s*\[?\(?([^\])]*)`)
)

func pythonGuards(text string) GuardFile {
	t := newLineText(text)
	var g GuardFile
	type open struct {
		c   ClassSpan
		ind int
	}
	var stack []open
	var decos []GuardDecl
	sawRoute := false
	for i, l := range t.lines {
		n := i + 1
		tr := strings.TrimSpace(l)
		if tr == "" || strings.HasPrefix(tr, "#") {
			continue
		}
		for len(stack) > 0 && n > stack[len(stack)-1].c.End {
			stack = stack[:len(stack)-1]
		}
		if m := pyBeforeReq.FindStringSubmatch(l); m != nil {
			if m[1] != "" {
				// @bp.before_request above a def: the def's name.
				for j := i + 1; j < len(t.lines) && j < i+5; j++ {
					if dm := gdPyDef.FindStringSubmatch(t.lines[j]); dm != nil {
						g.Decls = append(g.Decls, GuardDecl{Name: dm[1], Written: oneLine(tr), Line: n, Scope: GuardGroup, Var: m[1]})
						break
					}
				}
			} else {
				g.Decls = append(g.Decls, GuardDecl{Name: m[5], Written: oneLine(tr), Line: n, Scope: GuardGroup, Var: m[3]})
			}
			continue
		}
		if m := pyDecorator.FindStringSubmatch(l); m != nil {
			if pyRouteDeco.MatchString(m[1]) {
				sawRoute = true
				decos = nil
				continue
			}
			d := GuardDecl{Name: lastName(m[1]), Qual: m[1], Written: oneLine(tr), Line: n}
			if dm := pyDecoGuards.FindStringSubmatch(l); dm != nil {
				for _, a := range splitTop(dm[2]) {
					if a = strings.TrimSpace(a); a != "" {
						decos = append(decos, GuardDecl{Name: lastName(a), Qual: a, Written: oneLine(tr), Line: n})
					}
				}
				continue
			}
			if m[1] == "staticmethod" || m[1] == "classmethod" || m[1] == "property" || strings.HasSuffix(m[1], ".setter") ||
				strings.HasPrefix(m[1], "pytest") || m[1] == "action" || strings.HasSuffix(m[1], "api_view") {
				continue
			}
			decos = append(decos, d)
			continue
		}
		if m := pyClass.FindStringSubmatch(l); m != nil {
			c := ClassSpan{Name: m[2], Start: n, End: t.pyBlockEnd(n)}
			if bases := splitTop(m[3]); len(bases) > 0 {
				c.Super = lastName(bases[0])
			}
			g.Classes = append(g.Classes, c)
			stack = append(stack, open{c, len(m[1])})
			decos, sawRoute = nil, false
			continue
		}
		if m := gdPyDef.FindStringSubmatch(l); m != nil {
			cls := ""
			if len(stack) > 0 {
				cls = stack[len(stack)-1].c.Name
			}
			for _, d := range decos {
				d.Scope, d.Method, d.Class = GuardRoute, m[1], cls
				g.Decls = append(g.Decls, d)
			}
			decos, sawRoute = nil, false
			continue
		}
		_ = sawRoute
		decos = nil
		if m := pyClassAttr.FindStringSubmatch(l); m != nil && len(stack) > 0 {
			val := strings.Trim(strings.TrimSpace(m[2]), "()[] ,")
			for _, a := range splitTop(val) {
				if a = strings.TrimSpace(a); a != "" {
					g.Decls = append(g.Decls, GuardDecl{Name: lastName(a), Qual: a, Written: oneLine(tr), Line: n,
						Scope: GuardController, Class: stack[len(stack)-1].c.Name, Pattern: "attr:" + m[1]})
				}
			}
		}
	}
	return g
}

// DjangoSettings is what a Django settings module says about what runs
// before every view: MIDDLEWARE and REST_FRAMEWORK's default
// authentication and permission classes.
type DjangoSettings struct {
	Middleware []GuardDecl
	// Defaults are keyed by the class attribute a view sets to override
	// them: authentication_classes, permission_classes.
	Defaults map[string][]GuardDecl
}

var (
	djListStart = relazy.New(`^(MIDDLEWARE|MIDDLEWARE_CLASSES)\s*=\s*[\[(]`)
	djRFStart   = relazy.New(`^REST_FRAMEWORK\s*=\s*\{`)
	djRFKey     = relazy.New(`['"](DEFAULT_AUTHENTICATION_CLASSES|DEFAULT_PERMISSION_CLASSES|DEFAULT_THROTTLE_CLASSES)['"]\s*:`)
	djDotted    = relazy.New(`['"]([\w.]+)['"]`)
)

// ReadDjangoSettings reads a Django settings module.
func ReadDjangoSettings(text string) DjangoSettings {
	s := DjangoSettings{Defaults: map[string][]GuardDecl{}}
	t := newLineText(text)
	list, key := "", ""
	inRF := false
	for i, l := range t.lines {
		n := i + 1
		tr := strings.TrimSpace(l)
		if strings.HasPrefix(tr, "#") {
			continue
		}
		if djListStart.MatchString(l) {
			list = "mw"
			continue
		}
		if djRFStart.MatchString(l) {
			inRF = true
			continue
		}
		if inRF {
			if m := djRFKey.FindStringSubmatch(l); m != nil {
				key = map[string]string{"DEFAULT_AUTHENTICATION_CLASSES": "authentication_classes",
					"DEFAULT_PERMISSION_CLASSES": "permission_classes", "DEFAULT_THROTTLE_CLASSES": "throttle_classes"}[m[1]]
				l = l[strings.Index(l, ":")+1:]
			}
			if key != "" {
				for _, m := range djDotted.FindAllStringSubmatch(l, -1) {
					s.Defaults[key] = append(s.Defaults[key], GuardDecl{Name: lastName(m[1]), Qual: m[1], Written: oneLine(tr), Line: n, Scope: GuardGlobal})
				}
				if strings.Contains(l, ")") || strings.Contains(l, "]") {
					key = ""
				}
			}
			if strings.HasPrefix(l, "}") {
				inRF, key = false, ""
			}
			continue
		}
		if list == "mw" {
			for _, m := range djDotted.FindAllStringSubmatch(l, -1) {
				s.Middleware = append(s.Middleware, GuardDecl{Name: lastName(m[1]), Qual: m[1], Written: oneLine(tr), Line: n, Scope: GuardGlobal})
			}
			if strings.HasPrefix(tr, "]") || strings.HasPrefix(tr, ")") {
				list = ""
			}
		}
	}
	return s
}

// ---- Elixir: Phoenix ----

var (
	exPipeline  = relazy.New(`^\s*pipeline\s+:(\w+)\s+do\b`)
	exPlug      = relazy.New(`^\s*plug\s*\(?\s*([:\w.]+)(.*)$`)
	exScope     = relazy.New(`^\s*scope\b.*\bdo\s*$`)
	exPipeThru  = relazy.New(`^\s*pipe_through\s*\(?\s*(\[[^\]]*\]|:\w+)`)
	exModule    = relazy.New(`^\s*defmodule\s+([\w.]+)\s+do\b`)
	exWhenIn    = relazy.New(`when\s+action\s+(not\s+)?in\s+(\[[^\]]*\])`)
	exPipelines = map[string]bool{}
)

func elixirGuards(text string) GuardFile {
	_ = exPipelines
	t := newLineText(text)
	var g GuardFile
	pipelines := map[string][]GuardDecl{}
	curPipe, pipeEnd := "", 0
	var mod *ClassSpan
	type sc struct{ end int }
	var scopes []sc
	for i, l := range t.lines {
		n := i + 1
		for len(scopes) > 0 && n > scopes[len(scopes)-1].end {
			scopes = scopes[:len(scopes)-1]
		}
		if curPipe != "" && n > pipeEnd {
			curPipe = ""
		}
		if m := exModule.FindStringSubmatch(l); m != nil && mod == nil {
			g.Classes = append(g.Classes, ClassSpan{Name: lastName(m[1]), Start: n, End: t.indentEnd(n)})
			mod = &g.Classes[len(g.Classes)-1]
			continue
		}
		if m := exPipeline.FindStringSubmatch(l); m != nil {
			curPipe, pipeEnd = m[1], t.indentEnd(n)
			continue
		}
		if strings.TrimSpace(l) == "plug(" && i+1 < len(t.lines) {
			// plug(
			//   Guardian.Plug.Pipeline,
			l = "plug(" + strings.TrimSpace(t.lines[i+1])
		}
		if m := exPlug.FindStringSubmatch(l); m != nil {
			rest := m[2]
			stmt := l
			if strings.TrimSpace(m[1]) == "" || strings.HasSuffix(strings.TrimSpace(l), "(") {
				stmt = l + " " + nextLines(t.lines, i, 4)
			}
			name := strings.TrimSuffix(m[1], ",")
			if name == "" {
				if mm := exPlugParen.FindStringSubmatch(stmt); mm != nil {
					name = mm[1]
				}
			}
			if name == "" {
				continue
			}
			d := GuardDecl{Name: strings.TrimPrefix(lastName(name), ":"), Qual: name, Written: oneLine(strings.TrimSpace(l)), Line: n}
			if strings.HasPrefix(name, ":") {
				d.Name = strings.TrimPrefix(name, ":")
			}
			if curPipe != "" {
				d.Scope = GuardGroup
				pipelines[curPipe] = append(pipelines[curPipe], d)
				continue
			}
			if mod != nil && len(scopes) == 0 {
				d.Scope, d.Class = GuardController, mod.Name
				if wm := exWhenIn.FindStringSubmatch(rest); wm != nil {
					if wm[1] != "" {
						d.Except = symbolList(wm[2])
					} else {
						d.Only = symbolList(wm[2])
					}
				}
				g.Decls = append(g.Decls, d)
			}
			continue
		}
		if exScope.MatchString(l) {
			scopes = append(scopes, sc{t.indentEnd(n)})
			continue
		}
		if m := exPipeThru.FindStringSubmatch(l); m != nil {
			end := len(t.lines)
			if len(scopes) > 0 {
				end = scopes[len(scopes)-1].end
			}
			for _, p := range symbolList(m[1]) {
				if plugs, ok := pipelines[p]; ok {
					for _, d := range plugs {
						d.From, d.To = n, end
						d.Written = "pipe_through :" + p + " → " + d.Written
						g.Decls = append(g.Decls, d)
					}
				}
			}
		}
	}
	return g
}

// ---- Rust: Actix, Axum ----

var (
	rsWrap      = relazy.New(`\.\s*wrap\s*\(`)
	rsLayer     = relazy.New(`\.\s*(?:layer|route_layer)\s*\(`)
	rsFromReq   = relazy.New(`impl(?:<[^>]*>)?\s+(?:[\w:]+::)?(FromRequest|FromRequestParts)(?:<[^>]*>)?\s+for\s+(\w+)`)
	rsAppNew    = relazy.New(`\bApp\s*::\s*new\s*\(`)
	rsRouterNew = relazy.New(`\bRouter\s*::\s*new\s*\(`)
	rsRouterUse = relazy.New(`\baxum\b[\s\S]*\bRouter\b|\bRouter\b[\s\S]*\baxum\b`)
)

// axumLayers reads every `.layer(X)` and `.route_layer(X)` of a file that
// uses axum's Router, by line. The call may start on any line of a chain, and
// several may share one (`.layer(ServiceBuilder::new().layer(A).layer(B))`),
// so the whole text is scanned rather than the first call of each line. A
// ServiceBuilder argument is not itself a layer: it groups the layers chained
// inside it, which the scan reads on their own.
func axumLayers(t lineText) map[int][]GuardDecl {
	if !rsRouterNew.MatchString(t.text) && !rsRouterUse.MatchString(t.text) {
		return nil
	}
	out := map[int][]GuardDecl{}
	for _, m := range rsLayer.FindAllStringIndex(t.text, -1) {
		n := t.lineOf(m[0])
		tr := strings.TrimSpace(t.lines[n-1])
		if strings.HasPrefix(tr, "//") {
			continue
		}
		args, _ := SplitCallArgs(t.text, m[1]-1)
		for _, a := range args {
			if strings.HasPrefix(strings.TrimSpace(a), "ServiceBuilder") {
				continue
			}
			out[n] = append(out[n], GuardDecl{Name: rustTypeName(a), Qual: a, Written: oneLine(tr), Line: n, Scope: GuardGlobal, Var: "axum"})
		}
	}
	return out
}

func rustGuards(text string) GuardFile {
	t := newLineText(text)
	var g GuardFile
	app := false
	layers := axumLayers(t)
	for i, l := range t.lines {
		n := i + 1
		tr := strings.TrimSpace(l)
		if strings.HasPrefix(tr, "//") {
			continue
		}
		if rsAppNew.MatchString(l) {
			app = true
		}
		if m := rsWrap.FindStringIndex(l); m != nil && app {
			args, _ := SplitCallArgs(t.text, t.offsets[i]+m[1]-1)
			for _, a := range args {
				g.Decls = append(g.Decls, GuardDecl{Name: rustTypeName(a), Qual: a, Written: oneLine(tr), Line: n, Scope: GuardGlobal, Var: "actix"})
			}
		}
		g.Decls = append(g.Decls, layers[n]...)
		if m := rsFromReq.FindStringSubmatch(l); m != nil {
			// An extractor: a handler that takes a T runs T::from_request first.
			g.Decls = append(g.Decls, GuardDecl{Name: "from_request", Qual: m[2], Written: oneLine(tr), Line: n, Scope: GuardRoute,
				Class: m[2], Pattern: "extractor:" + m[2], Var: m[1]})
		}
	}
	return g
}

// ---- Next.js middleware ----

var nextMatcher = relazy.New(`matcher\s*:\s*(\[[^\]]*\]|"[^"]*"|'[^']*')`)
var nextMwFunc = relazy.New(`(?:export\s+(?:default\s+)?(?:async\s+)?function\s+(\w+)|async\s+function\s+(middleware)\s*\(|export\s+default\s+(\w+)\s*\()`)

// NextMiddleware reads a Next.js root middleware file: the function that
// runs and the matcher patterns it runs for (none: every path).
func NextMiddleware(text string) (name, written string, line int, matchers []string) {
	t := newLineText(text)
	for i, l := range t.lines {
		if m := nextMwFunc.FindStringSubmatch(l); m != nil && name == "" {
			name, written, line = gdFirst(m[2], m[1], m[3]), oneLine(l), i+1
		}
		// export default withAuth(async function middleware(req) {...}):
		// the function that runs is the named one inside the wrapper.
		if m := nextMwFunc.FindStringSubmatch(l); m != nil && m[2] != "" && name != m[2] {
			written = oneLine(written + " " + strings.TrimSpace(l))
			name = m[2]
		}
	}
	if name == "" {
		return "", "", 0, nil
	}
	if m := nextMatcher.FindStringSubmatch(text); m != nil {
		for _, p := range quotedRe.FindAllStringSubmatch(m[1], -1) {
			matchers = append(matchers, p[1])
		}
	}
	return name, written, line, matchers
}

// NextMatch reports whether a Next.js matcher matches a route path
// (/dashboard/:path* matches /dashboard and every path below it).
func NextMatch(matcher, route string) bool {
	m := strings.TrimSuffix(matcher, "/")
	r := strings.TrimSuffix(route, "/")
	if strings.HasSuffix(m, "/:path*") {
		base := strings.TrimSuffix(m, "/:path*")
		return r == base || strings.HasPrefix(r, base+"/")
	}
	if strings.HasSuffix(m, "/:path+") {
		return strings.HasPrefix(r, strings.TrimSuffix(m, "/:path+")+"/")
	}
	return routePatternEqual(m, r)
}

// routePatternEqual compares two route paths with their parameters folded:
// /p/:topic, /p/{topic} and /p/<topic> are one.
func routePatternEqual(a, b string) bool {
	return foldParams(a) == foldParams(b)
}

var paramFold = relazy.New(`:\w+|\{[^}]+\}|<[^>]+>|\[[^\]]+\]`)

func foldParams(p string) string {
	p = strings.TrimSuffix(p, "/")
	if p == "" {
		p = "/"
	}
	return paramFold.ReplaceAllString(p, "{}")
}

// RoutePathMatches reports whether a route path matches a framework guard
// pattern written as a path: exact with parameters folded, or a prefix
// ending in * (Nest 'articles/*').
func RoutePathMatches(pattern, route string) bool {
	pattern = "/" + strings.TrimPrefix(pattern, "/")
	if strings.HasSuffix(pattern, "*") {
		base := foldParams(strings.TrimSuffix(strings.TrimSuffix(pattern, "*"), "/"))
		r := foldParams(route)
		return r == base || strings.HasPrefix(r, base+"/")
	}
	return routePatternEqual(pattern, route)
}

// RouteSuffixMatches reports whether a route path ends with the pattern,
// segment-aligned and with parameters folded: a Nest forRoutes path is
// written without the global prefix the route is served under.
func RouteSuffixMatches(pattern, route string) bool {
	p := foldParams("/" + strings.TrimPrefix(pattern, "/"))
	r := foldParams(route)
	return r == p || strings.HasSuffix(r, p)
}

var (
	csTypeof    = relazy.New(`typeof\s*\(\s*([\w.]+)\s*\)`)
	exPlugParen = relazy.New(`plug\s*\(\s*([:\w.]+)`)
	quotedRe    = relazy.New(`["']([^"']+)["']`)
)

// rustTypeName names what a Rust middleware expression builds: the type of
// Logger::default() or Cors::new(), the function of cors::cors().
func rustTypeName(a string) string {
	a = strings.TrimSpace(a)
	if i := strings.Index(a, "("); i >= 0 {
		a = a[:i]
	}
	segs := strings.Split(a, "::")
	last := segs[len(segs)-1]
	if len(segs) > 1 && (last == "default" || last == "new" || strings.HasPrefix(last, "new_") || strings.HasPrefix(last, "with_")) {
		return segs[len(segs)-2]
	}
	if len(segs) > 1 && last != "" && unicode.IsLower(rune(last[0])) {
		// `CorsLayer::permissive()`: a constructor of the type before it.
		if prev := segs[len(segs)-2]; prev != "" && unicode.IsUpper(rune(prev[0])) {
			return prev
		}
	}
	return last
}

var jsKeywords = map[string]bool{"if": true, "for": true, "while": true, "switch": true, "return": true, "catch": true, "function": true}
