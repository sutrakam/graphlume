package registry

import "strings"

// # What a Kotlin extension function extends
//
// `fun ProcessedArgument<T, T>.pair()` is a function written outside any type
// and called as a method of one: `argument().pair()`. Its qualified name is a
// free function's, so nothing in the index said which type it extends, and a
// call could only be bound by its name: two functions called pair (one on
// ProcessedArgument, one on NullableOption) left `argument().pair()` unbound.
// The declaration states the type, and the signature the parser stores holds
// the declaration up to the body, so the type is read from there.
//
// extendsColumn selects the signature only where it can name one: a Kotlin
// function whose signature has a `.` at all. Every other row reads ”, so the
// column costs nothing outside Kotlin.
//
// A C# method's signature is selected too where it says `static`: the
// modifiers and the `this` of an extension method's first parameter are read
// from it (CSharpStatic).
//
// A Kotlin signature that says `expect` or `actual` is selected for any kind:
// the modifier is read from it (KotlinPlatformDecl).
//
// A Swift function's is selected for its argument labels
// (model.SwiftLabelsOfSignature), unless it declares no parameters, and a Rust
// function's for its parameter types (model.RustParameterKeys) likewise.
const extendsColumn = `CASE WHEN (s.kind IN ('function', 'method') AND ((f.language = 'kotlin' AND instr(s.signature, '.') > 0) OR (f.language = 'c_sharp' AND instr(s.signature, 'static') > 0))) OR (f.language = 'kotlin' AND (instr(s.signature, 'actual ') > 0 OR instr(s.signature, 'expect ') > 0)) OR (f.language = 'swift' AND s.kind IN ('function', 'method') AND s.param_count <> 0) OR (f.language = 'rust' AND s.kind IN ('function', 'method') AND s.param_count > 1) THEN s.signature WHEN f.language = 'swift' AND s.kind = 'class' AND instr(s.signature, 'extension') > 0 THEN s.signature || CASE WHEN EXISTS (SELECT 1 FROM symbols m WHERE m.file_id = s.file_id AND m.name = 'init' AND m.start_line > s.start_line AND m.start_line <= s.end_line) THEN char(10) || '` + swiftExtensionInitMark + `' ELSE '' END ELSE '' END`

// KotlinPlatformDecl reads the Kotlin Multiplatform modifiers of a
// declaration from its signature: expect for `expect fun f()` or `expect
// class Buffer`, actual for `actual override fun readUtf8()`. Only the
// modifiers before the declaration's keyword count, so a parameter or a
// default value spelled `actual` does not.
func KotlinPlatformDecl(sig string) (expect, actual bool) {
	for _, w := range strings.Fields(sig) {
		switch w {
		case "expect":
			expect = true
		case "actual":
			actual = true
		case "fun", "class", "interface", "object", "val", "var", "typealias", "constructor", "enum":
			return expect, actual
		}
		if strings.ContainsAny(w, "(<:=.") && !strings.HasPrefix(w, "@") {
			return expect, actual
		}
	}
	return expect, actual
}

// KotlinExtension reads the receiver type of a Kotlin extension function from
// its signature, as the parser stored it (`fun <T : Any> ProcessedArgument<T,
// T>.pair(): ...`). recv is the receiver's plain type name, without type
// arguments, nullability or package: ProcessedArgument. A receiver that is one
// of the function's own type parameters is read as the type that bounds it
// (`fun <T : TestCommand> T.parse(...)` extends TestCommand), and self is then
// true when the function declares that it returns the same parameter: it
// returns its receiver, whatever subtype that is (`fun <T : CliktCommand>
// T.withEnv(...): T`). recv is "" for a function that extends nothing, a
// receiver that is a function type, and a type parameter with no bound.
func KotlinExtension(sig, name string) (recv string, self bool) {
	if sig == "" || name == "" {
		return "", false
	}
	i := strings.Index(sig, "fun ")
	if i < 0 || (i > 0 && sig[i-1] != ' ') {
		return "", false
	}
	rest := strings.TrimSpace(sig[i+len("fun "):])
	bounds := map[string]string{}
	params := map[string]bool{}
	if strings.HasPrefix(rest, "<") {
		end := matchAngle(rest)
		if end < 0 {
			return "", false
		}
		for _, p := range splitTopLevel(rest[1:end]) {
			p = strings.TrimSpace(p)
			for _, mod := range []string{"reified ", "in ", "out "} {
				p = strings.TrimPrefix(p, mod)
			}
			pname, bound, _ := strings.Cut(p, ":")
			pname = strings.TrimSpace(pname)
			if pname == "" {
				continue
			}
			params[pname] = true
			if b := plainKotlinType(bound); b != "" {
				bounds[pname] = b
			}
		}
		for pname, b := range bounds {
			// `CommandT : T` where T is bounded in turn.
			for hops := 0; params[b] && hops < 4; hops++ {
				b = bounds[b]
			}
			if params[b] {
				b = ""
			}
			bounds[pname] = b
		}
		rest = strings.TrimSpace(rest[end+1:])
	}
	// The receiver runs to the `.` before the name, which is followed by the
	// parameter list. A name in backticks is the name without them.
	open := indexTopLevel(rest, '(')
	if open < 0 {
		return "", false
	}
	head := strings.TrimSpace(rest[:open])
	switch {
	case strings.HasSuffix(head, "."+name):
		head = head[:len(head)-len(name)-1]
	case strings.HasSuffix(head, ".`"+name+"`"):
		head = head[:len(head)-len(name)-3]
	default:
		return "", false
	}
	head = strings.TrimSpace(head)
	if head == "" || strings.HasPrefix(head, "(") || strings.Contains(head, "->") {
		return "", false
	}
	raw := strings.TrimSuffix(head, "?")
	if params[raw] {
		ret := ""
		if close := matchParen(rest, open); close > 0 {
			after := strings.TrimSpace(rest[close+1:])
			if strings.HasPrefix(after, ":") {
				ret = strings.TrimSpace(after[1:])
				if j := strings.IndexAny(ret, " ={"); j >= 0 {
					ret = ret[:j]
				}
			}
		}
		return bounds[raw], bounds[raw] != "" && ret == raw
	}
	return plainKotlinType(raw), false
}

// plainKotlinType is a written type as a name: `a.b.Foo<T>?` is Foo. A
// function type, or anything that does not start with a type's name, is "".
func plainKotlinType(t string) string {
	t = strings.TrimSpace(t)
	if j := indexTopLevel(t, '<'); j >= 0 {
		t = t[:j]
	}
	t = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(t), "?"))
	if k := strings.LastIndexByte(t, '.'); k >= 0 {
		t = t[k+1:]
	}
	if t == "" || t == "*" {
		return ""
	}
	for _, r := range t {
		if r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return ""
		}
	}
	return t
}

// matchAngle returns the index of the `>` that closes the `<` s starts with.
func matchAngle(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<':
			depth++
		case '>':
			if i > 0 && s[i-1] == '-' {
				continue // `->` in a function type
			}
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// matchParen returns the index of the `)` that closes the `(` at open.
func matchParen(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// indexTopLevel is the index of the first b outside angle brackets.
func indexTopLevel(s string, b byte) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == b && depth == 0:
			return i
		case c == '<':
			depth++
		case c == '>' && (i == 0 || s[i-1] != '-'):
			depth--
		}
	}
	return -1
}

// splitTopLevel splits a type parameter list at the commas outside brackets.
func splitTopLevel(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<', '(':
			depth++
		case '>', ')':
			if s[i] == '>' && i > 0 && s[i-1] == '-' {
				continue
			}
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

// CSharpStatic reads, from a C# method's signature as the parser stored it
// (`public static LambdaExpression Lambda(this MemberInfo member)`), whether
// the method is static and whether it is an extension method: static, with a
// first parameter marked `this`. A static method that is not an extension is
// called through its type's name, never on a value; an extension method is
// called on a value, never by its simple name outside the class declaring it.
//
// thisType is the plain name of the type an extension method extends, without
// namespace or type arguments: Action for `this Action action`, IEnumerable for
// `this IEnumerable<T> items`; "" for a type parameter it cannot name.
func CSharpStatic(sig, name string) (static, extension bool, thisType string) {
	if sig == "" || name == "" {
		return false, false, ""
	}
	// The modifiers are the words before the name, which is followed by its
	// type parameters or its parameter list.
	i := -1
	for from := 0; ; {
		j := strings.Index(sig[from:], name)
		if j < 0 {
			break
		}
		j += from
		end := j + len(name)
		if (j == 0 || sig[j-1] == ' ') && end < len(sig) && (sig[end] == '(' || sig[end] == '<') {
			i = j
			break
		}
		from = end
	}
	if i < 0 {
		return false, false, ""
	}
	for _, w := range strings.Fields(sig[:i]) {
		if w == "static" {
			static = true
		}
	}
	if !static {
		return false, false, ""
	}
	open := strings.IndexByte(sig[i:], '(')
	if open < 0 {
		return true, false, ""
	}
	params := strings.TrimSpace(sig[i+open+1:])
	rest, ok := strings.CutPrefix(params, "this ")
	if !ok {
		return true, false, ""
	}
	// The parameter's type runs to the first character a plain type name
	// does not hold: `<` of its type arguments, `?`, `[`, or the space before
	// the parameter's name.
	rest = strings.TrimSpace(rest)
	end := strings.IndexAny(rest, "<?[ ,)")
	if end < 0 {
		end = len(rest)
	}
	typ := rest[:end]
	if j := strings.LastIndexByte(typ, '.'); j >= 0 {
		typ = typ[j+1:]
	}
	if typ == "" || generic(sig[i:i+open], typ) {
		return true, true, ""
	}
	return true, true, typ
}

// generic reports whether a method's head (`Get<T>`) declares a type parameter
// of this name.
func generic(head, typ string) bool {
	lt := strings.IndexByte(head, '<')
	if lt < 0 {
		return false
	}
	for _, p := range strings.Split(strings.Trim(head[lt:], "<>"), ",") {
		if strings.TrimSpace(p) == typ {
			return true
		}
	}
	return false
}

// CSharpThisClosed reports whether a C# extension method extends a generic
// type for particular type arguments: some type argument of its `this`
// parameter names none of the method's own type parameters
// (`Add<TValue>(this List<ValueTransformerConfiguration> v, ...)`,
// `Fill<T>(this Dictionary<string, T> d)`). Such an extension is no member of
// every List, and a call on a List of another element type reaches the
// library type's own member; the plain name ThisType keeps (List) cannot tell
// the two apart. False for anything else: `this IEnumerable<T>`, and
// `this Expression<Func<T, TProperty>>`, which every expression of a
// delegate type is.
func CSharpThisClosed(sig, name string) bool {
	if _, ext, _ := CSharpStatic(sig, name); !ext {
		return false
	}
	i := -1
	for from := 0; ; {
		j := strings.Index(sig[from:], name)
		if j < 0 {
			return false
		}
		j += from
		end := j + len(name)
		if (j == 0 || sig[j-1] == ' ') && end < len(sig) && (sig[end] == '(' || sig[end] == '<') {
			i = j
			break
		}
		from = end
	}
	open := strings.IndexByte(sig[i:], '(')
	head := sig[i : i+open]
	params := map[string]bool{}
	if lt := strings.IndexByte(head, '<'); lt >= 0 {
		for _, p := range strings.Split(strings.Trim(head[lt:], "<>"), ",") {
			params[strings.TrimSpace(p)] = true
		}
	}
	rest, _ := strings.CutPrefix(strings.TrimSpace(sig[i+open+1:]), "this ")
	rest = strings.TrimSpace(rest)
	lt := strings.IndexByte(rest, '<')
	if lt < 0 || strings.ContainsAny(rest[:lt], " ,)") {
		return false
	}
	end := matchAngle(rest[lt:])
	if end < 0 {
		return false
	}
	for _, a := range splitTopLevel(rest[lt+1 : lt+end]) {
		if !mentionsAny(a, params) {
			return true
		}
	}
	return false
}

// mentionsAny reports whether a type's text names any of the given type
// parameters, at any depth (`Func<T, TProperty>` names T).
func mentionsAny(typ string, params map[string]bool) bool {
	for _, w := range strings.FieldsFunc(typ, func(r rune) bool {
		return r != '_' && (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
	}) {
		if params[w] {
			return true
		}
	}
	return false
}
