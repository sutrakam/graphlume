package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ---------------------------------------------------------------- Laravel and Symfony (PHP)
//
// Laravel declares routes in routes/*.php as `Route::get(...)` statements,
// grouped by closures whose braces the scan counts. Symfony declares them as
// #[Route] attributes on controller classes and methods. Laravel's spelling is
// only read under a routes/ directory; Symfony's is the attribute itself.

var (
	laravelVerbCall = relazy.New(`(?:::|->)(get|post|put|patch|delete|any|match|resource|apiResource)\s*\(`)
	laravelPrefix   = relazy.New(`\bprefix\s*\(`)
	laravelPrefixKV = relazy.New(`['"]prefix['"]\s*=>`)
	laravelCtrlCall = relazy.New(`\bcontroller\s*\(\s*\\?(?:[\w\\]*\\)?(\w+)::class`)
	laravelCtrlKV   = relazy.New(`['"]controller['"]\s*=>\s*\\?(?:[\w\\]*\\)?(\w+)::class`)
	laravelClassArr = relazy.New(`\[\s*\\?(?:[\w\\]*\\)?(\w+)::class\s*,\s*['"](\w+)['"]\s*\]`)
	laravelAtStr    = relazy.New(`['"]\\?(?:[\w\\]*\\)?(\w+)@(\w+)['"]`)
	laravelClassLit = relazy.New(`^\\?(?:[\w\\]*\\)?(\w+)::class$`)
	laravelStr      = relazy.New(`^['"]([^'"]*)['"]$`)
	laravelWords    = relazy.New(`['"](\w+)['"]`)
	laravelOnlyOpt  = relazy.New(`->(only|except)\s*\(\s*(\[[^\]]*\]|['"]\w+['"])`)
	laravelOnlyCall = relazy.New(`->(?:only|except)\s*\(`)
	laravelOptKey   = relazy.New(`^['"](\w+)['"]\s*=>\s*(.*)$`)
	laravelOptPair  = relazy.New(`^['"]([\w./{}-]+)['"]\s*=>\s*['"](\w+)['"]$`)
)

// laravelResourceController reads the controller argument of
// Route::resource: 'CommentController', 'Api\\CommentController' or
// CommentController::class, as the class's short name.
func laravelResourceController(arg string) string {
	arg = strings.TrimSpace(arg)
	if m := laravelClassLit.FindStringSubmatch(arg); m != nil {
		return m[1]
	}
	if m := laravelStr.FindStringSubmatch(arg); m != nil && !strings.ContainsAny(m[1], "@ ") {
		c := m[1]
		if i := strings.LastIndex(c, "\\"); i >= 0 {
			c = c[i+1:]
		}
		if c != "" {
			return c
		}
	}
	return ""
}

// laravelResourceOptions reads Route::resource's options array:
// ['only' => [...]], ['except' => [...]], ['parameters' => ['x' => 'y']].
// ok is false when the argument is not a literal array or an option that
// changes the routes is not literal.
func laravelResourceOptions(arg string) (only, except map[string]bool, params map[string]string, ok bool) {
	arg = strings.TrimSpace(arg)
	var body string
	switch {
	case strings.HasPrefix(arg, "[") && strings.HasSuffix(arg, "]"):
		body = arg[1 : len(arg)-1]
	case strings.HasPrefix(arg, "array(") && strings.HasSuffix(arg, ")"):
		body = arg[len("array(") : len(arg)-1]
	default:
		return nil, nil, nil, false
	}
	params = map[string]string{}
	words := func(v string) (map[string]bool, bool) {
		v = strings.TrimSpace(v)
		if m := laravelStr.FindStringSubmatch(v); m != nil {
			return map[string]bool{m[1]: true}, true
		}
		var inner string
		switch {
		case strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]"):
			inner = v[1 : len(v)-1]
		case strings.HasPrefix(v, "array(") && strings.HasSuffix(v, ")"):
			inner = v[len("array(") : len(v)-1]
		default:
			return nil, false
		}
		set := map[string]bool{}
		for _, it := range splitTopLevel(inner) {
			m := laravelStr.FindStringSubmatch(it)
			if m == nil {
				return nil, false
			}
			set[m[1]] = true
		}
		return set, true
	}
	for _, kv := range splitTopLevel(body) {
		m := laravelOptKey.FindStringSubmatch(kv)
		if m == nil {
			return nil, nil, nil, false
		}
		switch m[1] {
		case "only", "except":
			set, good := words(m[2])
			if !good {
				return nil, nil, nil, false
			}
			if m[1] == "only" {
				only = set
			} else {
				except = set
			}
		case "parameters":
			v := strings.TrimSpace(m[2])
			if !strings.HasPrefix(v, "[") || !strings.HasSuffix(v, "]") {
				return nil, nil, nil, false
			}
			for _, it := range splitTopLevel(v[1 : len(v)-1]) {
				pm := laravelOptPair.FindStringSubmatch(it)
				if pm == nil {
					return nil, nil, nil, false
				}
				params[pm[1]] = pm[2]
			}
		}
		// names, middleware, as, where: they do not change which routes exist.
	}
	return only, except, params, true
}

func isLaravelRoutesFile(p string) bool {
	return strings.HasSuffix(p, ".php") && (strings.HasPrefix(p, "routes/") || strings.Contains(p, "/routes/"))
}

// phpBraceDelta is how much a line changes the brace depth, braces inside
// quoted strings and after a line comment aside: Laravel paths such as
// '/users/{id}' hold braces that are not blocks.
func phpBraceDelta(line string) int {
	d := 0
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote != 0:
			switch c {
			case '\\':
				i++
			case quote:
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '/' && i+1 < len(line) && line[i+1] == '/':
			return d
		case c == '#' && (i+1 >= len(line) || line[i+1] != '['):
			return d
		case c == '{':
			d++
		case c == '}':
			d--
		}
	}
	return d
}

// splitTopLevel splits an argument list on commas that are not nested in
// brackets, parentheses or quotes.
func splitTopLevel(s string) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			switch c {
			case '\\':
				i++
			case quote:
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			depth--
		case c == ',' && depth == 0:
			out = append(out, strings.TrimSpace(s[start:i]))
			start = i + 1
		}
	}
	if tail := strings.TrimSpace(s[start:]); tail != "" {
		out = append(out, tail)
	}
	return out
}

type laravelFrame struct {
	prefix, ctrl string
	depth        int
}

// laravelHandler reads the controller and action a route's last argument names.
func laravelHandler(arg, groupCtrl string) (recv, action string) {
	arg = strings.TrimSpace(arg)
	if m := laravelClassArr.FindStringSubmatch(arg); m != nil {
		return m[1], m[2]
	}
	if m := laravelAtStr.FindStringSubmatch(arg); m != nil {
		return m[1], m[2]
	}
	if m := laravelClassLit.FindStringSubmatch(arg); m != nil {
		return m[1], "__invoke"
	}
	if m := laravelStr.FindStringSubmatch(arg); m != nil && groupCtrl != "" && !strings.ContainsAny(m[1], "@ ") {
		return groupCtrl, m[1]
	}
	return "", ""
}

// phpPath is a path argument's literal, or UnreadPart for a value the file
// does not state: config('app.prefix'), self::BASE, "$version/x".
func phpPath(expr string) string {
	if m := laravelStr.FindStringSubmatch(expr); m != nil && (expr[0] == '\'' || !strings.Contains(m[1], "$")) {
		return m[1]
	}
	return UnreadPart
}

func laravelPrefixes(chain string) string {
	var p string
	for _, re := range []*relazy.Regexp{laravelPrefix, laravelPrefixKV} {
		for _, m := range re.FindAllStringIndex(chain, -1) {
			expr, _, _ := goFirstArg(chain[m[1]:])
			if expr != "" {
				p = webJoin(p, phpPath(expr))
			}
		}
	}
	return p
}

// IsLaravelAPIRoutesFile reports whether a file is Laravel's routes/api.php,
// whose routes a file elsewhere mounts under a prefix.
func IsLaravelAPIRoutesFile(path string) bool {
	return strings.HasSuffix(path, "/api.php") || path == "api.php"
}

func extractLaravel(path string, lines []string) []Route {
	conf := model.ConfidenceHigh
	if IsLaravelAPIRoutesFile(path) {
		// routes/api.php is mounted under a prefix (default /api) that the
		// framework's bootstrap states, not this file. MountPHPRoutes raises
		// it to high when a provider or bootstrap/app.php names the file.
		conf = model.ConfidenceMedium
	}
	var out []Route
	var stack []laravelFrame
	depth := 0
	cur := func() laravelFrame {
		if len(stack) == 0 {
			return laravelFrame{}
		}
		return stack[len(stack)-1]
	}

	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(trimmed, "Route::") {
			depth += phpBraceDelta(lines[i])
			for len(stack) > 0 && stack[len(stack)-1].depth > depth {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		// One statement: continuation lines that start with `->`, or an
		// argument list still open, belong to it.
		stmt := trimmed
		start, end := i, i
		for end+1 < len(lines) && end-start < 10 {
			if strings.HasSuffix(stmt, "{") {
				break // a group's body is its own statements
			}
			next := strings.TrimSpace(lines[end+1])
			open := strings.Count(stmt, "(") > strings.Count(stmt, ")")
			if !open && !strings.HasPrefix(next, "->") {
				break
			}
			stmt += " " + next
			end++
		}
		delta := 0
		for j := start; j <= end; j++ {
			delta += phpBraceDelta(lines[j])
		}
		before := cur()
		if loc := laravelVerbCall.FindStringSubmatchIndex(stmt); loc != nil {
			verb := stmt[loc[2]:loc[3]]
			args, _ := balancedArgs(stmt[loc[1]:])
			prefix := webJoin(before.prefix, laravelPrefixes(stmt[:loc[0]]))
			if prefix == "" {
				prefix = before.prefix
			}
			ctrl := before.ctrl
			if m := laravelCtrlCall.FindStringSubmatch(stmt[:loc[0]]); m != nil {
				ctrl = m[1]
			}
			out = append(out, laravelRoutes(verb, args, stmt[loc[1]:], prefix, ctrl, start+1, conf)...)
		} else if strings.Contains(stmt, "group(") && delta > 0 {
			f := laravelFrame{prefix: webJoin(before.prefix, laravelPrefixes(stmt)), ctrl: before.ctrl}
			if f.prefix == "" {
				f.prefix = before.prefix
			}
			if m := laravelCtrlCall.FindStringSubmatch(stmt); m != nil {
				f.ctrl = m[1]
			} else if m := laravelCtrlKV.FindStringSubmatch(stmt); m != nil {
				f.ctrl = m[1]
			}
			f.depth = depth + delta
			stack = append(stack, f)
		}
		depth += delta
		for len(stack) > 0 && stack[len(stack)-1].depth > depth {
			stack = stack[:len(stack)-1]
		}
		i = end
	}
	return out
}

// balancedArgs returns the text inside the parenthesis a verb call opens (the
// text passed starts just after the "("), split on top-level commas.
func balancedArgs(s string) ([]string, string) {
	depth := 1
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			switch c {
			case '\\':
				i++
			case quote:
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth == 0 {
				return splitTopLevel(s[:i]), s[i+1:]
			}
		}
	}
	return splitTopLevel(s), ""
}

var laravelResourceActions = []struct {
	action, method, suffix string
	api                    bool
}{
	{"index", "GET", "", true}, {"create", "GET", "/create", false}, {"store", "POST", "", true},
	{"show", "GET", "/{p}", true}, {"edit", "GET", "/{p}/edit", false},
	{"update", "PUT", "/{p}", true}, {"update", "PATCH", "/{p}", true}, {"destroy", "DELETE", "/{p}", true},
}

func laravelRoutes(verb string, args []string, after, prefix, groupCtrl string, line int, conf model.Confidence) []Route {
	mk := func(method, p, recv, action string) Route {
		return Route{Method: method, Path: p, Handler: action, HandlerRecv: recv,
			Framework: FrameworkLaravel, Line: line, Confidence: conf}
	}
	unq := func(a string) string {
		if m := laravelStr.FindStringSubmatch(strings.TrimSpace(a)); m != nil {
			return m[1]
		}
		return ""
	}
	switch verb {
	case "resource", "apiResource":
		if len(args) < 1 {
			return nil
		}
		name := unq(args[0])
		if name == "" {
			return nil
		}
		// The controller is the second argument; the third, when given, is
		// the options array.
		recv := ""
		if len(args) >= 2 {
			recv = laravelResourceController(args[1])
		}
		var only, except map[string]bool
		params := map[string]string{}
		if len(args) >= 3 {
			var ok bool
			only, except, params, ok = laravelResourceOptions(args[2])
			if !ok {
				// Options this reader cannot read declare a set of actions
				// it cannot know: emitting all seven would invent routes.
				return nil
			}
		}
		// Dotted names nest: photos.comments is /photos/{photo}/comments.
		segs := strings.Split(name, ".")
		param := func(seg string) string {
			// The parameter is named after the last path segment:
			// 'articles/{article}/comments' takes {comment}.
			name := seg[strings.LastIndex(seg, "/")+1:]
			if p, ok := params[name]; ok {
				return "{" + p + "}"
			}
			return "{" + railsSingular(name) + "}"
		}
		base := prefix
		for _, s := range segs[:len(segs)-1] {
			base = webJoin(base, s+"/"+param(s))
		}
		last := segs[len(segs)-1]
		base = webJoin(base, last)
		lastParam := param(last)
		for _, m := range laravelOnlyOpt.FindAllStringSubmatch(after, -1) {
			set := map[string]bool{}
			for _, w := range laravelWords.FindAllStringSubmatch(m[2], -1) {
				set[w[1]] = true
			}
			if m[1] == "only" {
				only = set
			} else {
				except = set
			}
		}
		if laravelOnlyCall.MatchString(after) && laravelOnlyOpt.FindStringIndex(after) == nil {
			return nil // ->only($actions): not a literal list
		}
		var out []Route
		for _, a := range laravelResourceActions {
			if verb == "apiResource" && !a.api {
				continue
			}
			if only != nil && !only[a.action] || except != nil && except[a.action] {
				continue
			}
			out = append(out, mk(a.method, base+strings.ReplaceAll(a.suffix, "{p}", lastParam), recv, a.action))
		}
		return out
	case "match":
		if len(args) < 2 {
			return nil
		}
		p := unq(args[1])
		var recv, action string
		if len(args) > 2 {
			recv, action = laravelHandler(args[2], groupCtrl)
		}
		var out []Route
		for _, w := range laravelWords.FindAllStringSubmatch(args[0], -1) {
			m := strings.ToUpper(w[1])
			if httpMethods[m] {
				out = append(out, mk(m, laravelPath(prefix, p), recv, action))
			}
		}
		return out
	}
	if len(args) < 1 {
		return nil
	}
	p := unq(args[0])
	if p == "" && !strings.HasPrefix(strings.TrimSpace(args[0]), "'") && !strings.HasPrefix(strings.TrimSpace(args[0]), `"`) {
		return nil
	}
	var recv, action string
	if len(args) > 1 {
		recv, action = laravelHandler(args[1], groupCtrl)
	}
	method := strings.ToUpper(verb)
	if verb == "any" {
		method = ""
	}
	return []Route{mk(method, laravelPath(prefix, p), recv, action)}
}

func laravelPath(prefix, p string) string {
	if p == "" {
		p = "/"
	}
	return webJoin(prefix, p)
}

// ---------------------------------------------------------------- Symfony attributes

var (
	symfonyAttr    = relazy.New(`^#\[\s*(?:\\?[\w\\]*\\)?Route\s*\(`)
	symfonyPathKey = relazy.New(`\bpath\s*:\s*['"]([^'"]*)['"]`)
	// A path given as a constant or an expression, by name or in first place.
	symfonyUnread   = relazy.New(`(?:Route\s*\(|\bpath\s*:)\s*(?:\\?[\w\\]+::\w|\$\w|['"][^'"]*['"]\s*\.)`)
	symfonyFirstStr = relazy.New(`Route\s*\(\s*['"]([^'"]*)['"]`)
	symfonyMethods  = relazy.New(`\bmethods\s*:\s*(\[[^\]]*\]|['"]\w+['"])`)
	phpClassDecl    = relazy.New(`^\s*(?:(?:abstract|final|readonly)\s+)*class\s+(\w+)`)
	phpFunctionDecl = relazy.New(`\bfunction\s+(\w+)\s*\(`)
	// {id:post} maps the parameter to an entity (Symfony 7.1), {id<\d+>} is
	// an inline requirement and {page?1} a default: the URL holds {id}.
	symfonyParam = relazy.New(`\{(\w+)(?::[\w.]+)?(?:<[^>]*>)?(?:\?[^}]*)?\}`)
)

// symfonyPath is a route path with each parameter as the URL spells it.
func symfonyPath(p string) string {
	if !strings.Contains(p, "{") {
		return p
	}
	return symfonyParam.ReplaceAllString(p, "{$1}")
}

func extractSymfony(lines []string) []Route {
	var out []Route
	var classPrefix, pending, className string
	havePending := false
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if m := phpClassDecl.FindStringSubmatch(trimmed); m != nil {
			className = m[1]
			if havePending {
				classPrefix = pending
			} else {
				classPrefix = ""
			}
			pending, havePending = "", false
			continue
		}
		if !symfonyAttr.MatchString(trimmed) {
			continue
		}
		text, end := readBalancedParen(lines, i, 15)
		p := ""
		if symfonyUnread.MatchString(text) {
			p = UnreadPart
		} else if m := symfonyPathKey.FindStringSubmatch(text); m != nil {
			p = m[1]
		} else if m := symfonyFirstStr.FindStringSubmatch(text); m != nil {
			p = m[1]
		}
		next := nextCodeLine(lines, end)
		if next >= 0 && phpClassDecl.MatchString(strings.TrimSpace(lines[next])) {
			pending, havePending = p, true
			i = end
			continue
		}
		handler := ""
		if next >= 0 {
			if m := phpFunctionDecl.FindStringSubmatch(lines[next]); m != nil {
				handler = m[1]
			}
		}
		methods := []string{""}
		if m := symfonyMethods.FindStringSubmatch(text); m != nil {
			methods = nil
			for _, w := range laravelWords.FindAllStringSubmatch(m[1], -1) {
				if um := strings.ToUpper(w[1]); httpMethods[um] {
					methods = append(methods, um)
				}
			}
		}
		for _, method := range methods {
			out = append(out, Route{
				Method: method, Path: symfonyPath(webJoin(classPrefix, p)), Handler: handler,
				HandlerRecv: className, Framework: FrameworkSymfony, Line: i + 1,
				Confidence: model.ConfidenceHigh,
			})
		}
		i = end
	}
	return out
}

// nextCodeLine is the first line after from that is neither blank, a comment,
// nor another attribute; -1 when there is none within a few lines.
func nextCodeLine(lines []string, from int) int {
	for j := from + 1; j < len(lines) && j < from+8; j++ {
		t := strings.TrimSpace(lines[j])
		if t == "" || strings.HasPrefix(t, "#[") || strings.HasPrefix(t, "//") ||
			strings.HasPrefix(t, "/*") || strings.HasPrefix(t, "*") {
			continue
		}
		return j
	}
	return -1
}
