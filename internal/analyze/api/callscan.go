package api

import (
	"sort"
	"strings"
)

// A route declaration is a call expression: a callee chain and an argument
// list. The readers in this package used to match one trimmed line, which
// loses a call the formatter wraps, a handler that is a function literal with
// commas in it, and a chain that continues on the next line. This file reads
// the calls of a file structurally instead: comments and literal contents are
// masked, brackets are paired, and every `name(args)` is returned with its
// receiver chain, its top-level arguments and the call it is chained on.
//
// It is a token-level reader, not a grammar: it pairs brackets and splits
// arguments, which is what a route declaration needs, and it is the same for
// every C-family language this package reads.

// scanLang selects the literal and comment rules of one language family.
type scanLang int

const (
	scanJS scanLang = iota
	scanGo
	scanRust
	scanCSharp
	scanKotlin
	scanJava
)

// codeView is a source text with a same-length masked copy: comments are
// blanked, and the contents of string, character and regex literals are
// blanked with their delimiters kept. Offsets are shared by both.
type codeView struct {
	src   string
	code  string
	lang  scanLang
	lines []int // offset of each line's first byte
	pair  map[int]int
	calls []scanCall
	built bool
	// starts is where the chain ending at each call name begins: a chain is
	// followed back only as far as the call before.
	starts map[int]int
}

// scanArg is one top-level argument, trimmed: [Start, End) in the source.
type scanArg struct{ Start, End int }

// scanCall is one call expression.
type scanCall struct {
	// Name is the last identifier of the callee: `get` in `router.get(`.
	Name string
	// NameStart is where Name begins; RecvStart is where the whole receiver
	// chain begins (equal to NameStart for a bare call).
	NameStart, RecvStart int
	// Open and Close are the offsets of the call's parentheses. A Kotlin call
	// written with a trailing lambda and no parentheses (`get { }`) has
	// Open == Close == the offset just after the name.
	Open, Close int
	Args        []scanArg
	// Generic is the text between the angle brackets written before the
	// parentheses: `T` in `MapGet<T>(` and in `get::<T>(`.
	Generic string
	// New marks `new Name(...)`.
	New bool
	// Prev is the index of the call this one is chained on (`a.b().c()`: c's
	// Prev is b), or -1.
	Prev int
	// Parent is the index of the innermost call whose parentheses or trailing
	// block hold this call, or -1.
	Parent int
	// BlockOpen and BlockClose are the braces of a block written directly
	// after the call (a Kotlin trailing lambda), or -1.
	BlockOpen, BlockClose int
}

var scanKeywords = map[string]bool{
	"if": true, "for": true, "while": true, "switch": true, "catch": true, "return": true,
	"function": true, "func": true, "fn": true, "match": true, "when": true, "typeof": true,
	"await": true, "else": true, "do": true, "try": true, "throw": true,
	"in": true, "of": true, "using": true, "lock": true, "foreach": true, "fixed": true,
	"loop": true, "unsafe": true, "async": true, "move": true, "sizeof": true,
	"yield": true, "case": true, "class": true, "object": true, "interface": true,
	"struct": true, "enum": true, "impl": true, "trait": true, "mod": true,
	"defer": true, "go": true, "finally": true, "companion": true,
	"const": true, "var": true, "val": true,
}

func newCodeView(src string, lang scanLang) *codeView {
	v := &codeView{src: src, lang: lang}
	v.code = maskSource(src, lang)
	v.lines = append(v.lines, 0)
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			v.lines = append(v.lines, i+1)
		}
	}
	return v
}

// line is the 1-based line of an offset.
func (v *codeView) line(off int) int {
	return sort.Search(len(v.lines), func(i int) bool { return v.lines[i] > off })
}

// text is the source between two offsets.
func (v *codeView) text(a, b int) string {
	if a < 0 {
		a = 0
	}
	if b > len(v.src) {
		b = len(v.src)
	}
	if a >= b {
		return ""
	}
	return v.src[a:b]
}

// arg is an argument's source text.
func (v *codeView) arg(a scanArg) string { return v.text(a.Start, a.End) }

// recv is the receiver expression a call is made on, without the final `.`
// or `::`: `web::scope("/api")` for `.service(` chained on it, "" for a bare
// call.
func (v *codeView) recv(c scanCall) string {
	s := strings.TrimSpace(v.text(c.RecvStart, c.NameStart))
	for _, suf := range []string{"?.", "!!.", "::", "."} {
		if strings.HasSuffix(s, suf) {
			return strings.TrimSpace(strings.TrimSuffix(s, suf))
		}
	}
	return s
}

// literal is the value of an argument that is one string literal and nothing
// else. ok is false for a concatenation, a template with a substitution, an
// identifier, or anything else that is not a literal in the syntax.
func (v *codeView) literal(a scanArg) (string, bool) {
	return stringLiteral(v.arg(a), v.lang)
}

// stringLiteral reads s as exactly one string literal of the language.
func stringLiteral(s string, lang scanLang) (string, bool) {
	s = strings.TrimSpace(s)
	if lang == scanCSharp {
		s = strings.TrimLeft(s, "@$")
	}
	if lang == scanRust && strings.HasPrefix(s, "r") {
		t := strings.TrimLeft(s[1:], "#")
		if strings.HasPrefix(t, `"`) {
			hashes := len(s) - 1 - len(t)
			end := `"` + strings.Repeat("#", hashes)
			if len(t) >= 1+len(end) && strings.HasSuffix(t, end) {
				body := t[1 : len(t)-len(end)]
				if !strings.Contains(body, end) {
					return body, true
				}
			}
			return "", false
		}
	}
	if len(s) < 2 {
		return "", false
	}
	q := s[0]
	switch q {
	case '"':
	case '\'':
		if lang != scanJS {
			return "", false
		}
	case '`':
		if lang != scanJS && lang != scanGo {
			return "", false
		}
	default:
		return "", false
	}
	if s[len(s)-1] != q {
		return "", false
	}
	body := s[1 : len(s)-1]
	for i := 0; i < len(body); i++ {
		switch {
		case body[i] == '\\' && q != '`':
			i++
		case body[i] == q:
			return "", false
		case q == '`' && lang == scanJS && body[i] == '$' && i+1 < len(body) && body[i+1] == '{':
			return "", false
		}
	}
	if q != '`' {
		body = strings.NewReplacer(`\/`, `/`, `\\`, `\`, `\"`, `"`, `\'`, `'`).Replace(body)
	}
	return body, true
}

// maskSource blanks comments and literal contents, keeping length, newlines
// and the literal delimiters.
func maskSource(src string, lang scanLang) string {
	b := []byte(src)
	n := len(b)
	blank := func(from, to int) {
		for i := from; i < to && i < n; i++ {
			if b[i] != '\n' {
				b[i] = ' '
			}
		}
	}
	prevSignificant := func(i int) byte {
		for j := i - 1; j >= 0; j-- {
			if b[j] != ' ' && b[j] != '\t' && b[j] != '\n' && b[j] != '\r' {
				return b[j]
			}
		}
		return 0
	}
	i := 0
	for i < n {
		c := src[i]
		switch {
		case c == '/' && i+1 < n && src[i+1] == '/':
			j := i
			for j < n && src[j] != '\n' {
				j++
			}
			blank(i, j)
			i = j
		case c == '/' && i+1 < n && src[i+1] == '*':
			depth, j := 1, i+2
			for j < n && depth > 0 {
				switch {
				case src[j] == '*' && j+1 < n && src[j+1] == '/':
					depth--
					j += 2
				case (lang == scanRust || lang == scanKotlin) && src[j] == '/' && j+1 < n && src[j+1] == '*':
					depth++
					j += 2
				default:
					j++
				}
			}
			blank(i, j)
			i = j
		case c == '"' && (lang == scanKotlin || lang == scanJava || lang == scanCSharp) && strings.HasPrefix(src[i:], `"""`):
			j := strings.Index(src[i+3:], `"""`)
			end := n
			if j >= 0 {
				end = i + 3 + j + 3
			}
			blank(i+1, end-1)
			i = end
		case c == '"' && lang == scanCSharp && i > 0 && (src[i-1] == '@' || (i > 1 && src[i-1] == '$' && src[i-2] == '@')):
			j := i + 1
			for j < n {
				if src[j] == '"' {
					if j+1 < n && src[j+1] == '"' {
						j += 2
						continue
					}
					break
				}
				j++
			}
			blank(i+1, j)
			i = j + 1
		case c == '"' && lang == scanRust && i > 0 && (src[i-1] == 'r' || src[i-1] == '#'):
			k := i - 1
			hashes := 0
			for k >= 0 && src[k] == '#' {
				hashes++
				k--
			}
			if k >= 0 && src[k] == 'r' {
				end := `"` + strings.Repeat("#", hashes)
				j := strings.Index(src[i+1:], end)
				stop := n
				if j >= 0 {
					stop = i + 1 + j
				}
				blank(i+1, stop)
				i = stop + len(end)
				continue
			}
			fallthrough
		case c == '"':
			j := i + 1
			for j < n && src[j] != '"' && src[j] != '\n' {
				if src[j] == '\\' {
					j++
				}
				j++
			}
			blank(i+1, j)
			i = j + 1
		case c == '`' && (lang == scanJS || lang == scanGo):
			j := i + 1
			for j < n && src[j] != '`' {
				if src[j] == '\\' && lang == scanJS {
					j++
				}
				j++
			}
			blank(i+1, j)
			i = j + 1
		case c == '\'':
			if lang == scanRust {
				// A lifetime ('a) has no closing quote; a char literal does.
				switch {
				case i+2 < n && src[i+1] != '\\' && src[i+2] == '\'':
					blank(i+1, i+2)
					i += 3
				case i+1 < n && src[i+1] == '\\':
					j := i + 2
					for j < n && src[j] != '\'' && src[j] != '\n' {
						j++
					}
					blank(i+1, j)
					i = j + 1
				default:
					i++
				}
				continue
			}
			j := i + 1
			for j < n && src[j] != '\'' && src[j] != '\n' {
				if src[j] == '\\' {
					j++
				}
				j++
			}
			blank(i+1, j)
			i = j + 1
		case c == '/' && lang == scanJS:
			// A regex literal starts where an operand may: after an operator
			// or an opening bracket, never after a value.
			p := prevSignificant(i)
			if p == 0 || strings.IndexByte("(,=:[!&|?{};", p) >= 0 {
				j := i + 1
				inClass := false
				for j < n && src[j] != '\n' {
					if src[j] == '\\' {
						j += 2
						continue
					}
					if src[j] == '[' {
						inClass = true
					} else if src[j] == ']' {
						inClass = false
					} else if src[j] == '/' && !inClass {
						break
					}
					j++
				}
				if j < n && src[j] == '/' {
					blank(i+1, j)
					i = j + 1
					continue
				}
			}
			i++
		default:
			i++
		}
	}
	return string(b)
}

func isIdentByte(c byte) bool {
	return c == '_' || c == '$' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

// build pairs the brackets and collects the calls, once.
func (v *codeView) build() {
	if v.built {
		return
	}
	v.built = true
	code := v.code
	v.pair = make(map[int]int)
	var stack []int
	for i := 0; i < len(code); i++ {
		switch code[i] {
		case '(', '[', '{':
			stack = append(stack, i)
		case ')', ']', '}':
			want := map[byte]byte{')': '(', ']': '[', '}': '{'}[code[i]]
			// A stray closer is skipped; an unclosed opener of another kind
			// is dropped so one typo does not unpair the rest of the file.
			for k := len(stack) - 1; k >= 0; k-- {
				if code[stack[k]] == want {
					v.pair[stack[k]] = i
					v.pair[i] = stack[k]
					stack = stack[:k]
					break
				}
			}
		}
	}

	closeOf := map[int]int{} // offset of a call's last byte (`)` or `}`) -> call index
	for i := 0; i < len(code); i++ {
		var c scanCall
		var ok bool
		switch {
		case code[i] == '(':
			c, ok = v.callAt(i)
		case code[i] == '{' && v.lang == scanKotlin:
			c, ok = v.blockCallAt(i)
		}
		if !ok {
			continue
		}
		v.calls = append(v.calls, c)
	}
	// Chains and nesting need every call's extent, so they are linked after
	// all of them are known.
	for i := range v.calls {
		c := &v.calls[i]
		closeOf[c.Close] = i
		if c.BlockClose >= 0 {
			closeOf[c.BlockClose] = i
		}
	}
	for i := range v.calls {
		c := &v.calls[i]
		c.Prev = -1
		if c.RecvStart < c.NameStart {
			j := c.NameStart - 1
			for j >= 0 && (code[j] == ' ' || code[j] == '\t' || code[j] == '\n' || code[j] == '\r') {
				j--
			}
			for j >= 0 && (code[j] == '.' || code[j] == ':' || code[j] == '?' || code[j] == '!') {
				j--
			}
			for j >= 0 && (code[j] == ' ' || code[j] == '\t' || code[j] == '\n' || code[j] == '\r') {
				j--
			}
			if p, has := closeOf[j]; has && p != i {
				c.Prev = p
			}
		}
	}
	// Innermost enclosing call: calls are ordered by where they open, so a
	// stack of open extents gives each call its parent.
	type ext struct{ idx, end int }
	var open []ext
	order := make([]int, len(v.calls))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return v.calls[order[a]].Open < v.calls[order[b]].Open })
	for _, i := range order {
		c := &v.calls[i]
		for len(open) > 0 && open[len(open)-1].end < c.Open {
			open = open[:len(open)-1]
		}
		c.Parent = -1
		if len(open) > 0 {
			c.Parent = open[len(open)-1].idx
		}
		end := c.Close
		if c.BlockClose > end {
			end = c.BlockClose
		}
		open = append(open, ext{i, end})
	}
}

// allCalls returns every call of the file in source order.
func (v *codeView) allCalls() []scanCall {
	v.build()
	return v.calls
}

// identBefore reads the identifier that ends just before offset end (after
// skipping spaces on the same line), returning where it starts.
func (v *codeView) identBefore(end int) (start int, name string, ok bool) {
	code := v.code
	j := end
	for j > 0 && (code[j-1] == ' ' || code[j-1] == '\t') {
		j--
	}
	k := j
	for k > 0 && isIdentByte(code[k-1]) {
		k--
	}
	if k == j {
		return 0, "", false
	}
	if code[k] >= '0' && code[k] <= '9' {
		return 0, "", false
	}
	return k, code[k:j], true
}

// genericBefore reads a `<...>` type-argument list that ends just before end.
func (v *codeView) genericBefore(end int) (start int, body string, ok bool) {
	code := v.code
	j := end
	for j > 0 && (code[j-1] == ' ' || code[j-1] == '\t') {
		j--
	}
	if j == 0 || code[j-1] != '>' || (j > 1 && (code[j-2] == '=' || code[j-2] == '-')) {
		return 0, "", false
	}
	depth, braces := 0, 0
	for k := j - 1; k >= 0 && j-k < 400; k-- {
		switch c := code[k]; {
		case c == '>':
			depth++
		case c == '<':
			depth--
			if depth == 0 {
				// An object type, `get<{ Querystring: Q }>(`, opens right after
				// the name; `a < b) { } c > (d)` does not balance.
				if braces != 0 || strings.Contains(code[k+1:j-1], "{") && (k == 0 || !isIdentByte(code[k-1]) || strings.Count(code[k:j], "(") != strings.Count(code[k:j], ")")) {
					return 0, "", false
				}
				return k, code[k+1 : j-1], true
			}
		case v.lang == scanJS && c == '}':
			braces++
		case v.lang == scanJS && c == '{':
			if braces--; braces < 0 {
				return 0, "", false
			}
		case v.lang == scanJS && (c == ';' || c == '|' || c == '"') && braces > 0:
		case isIdentByte(c), c == ' ', c == ',', c == '.', c == ':', c == '[', c == ']', c == '?', c == '&', c == '\'', c == '*', c == '(', c == ')', c == '\t', c == '\n':
		default:
			return 0, "", false
		}
	}
	return 0, "", false
}

// callAt builds the call whose opening parenthesis is at open.
func (v *codeView) callAt(open int) (scanCall, bool) {
	closeAt, has := v.pair[open]
	if !has {
		return scanCall{}, false
	}
	nameEnd := open
	generic := ""
	if v.lang != scanGo {
		if gs, body, ok := v.genericBefore(open); ok {
			generic = body
			nameEnd = gs
			// Rust's turbofish puts `::` between the name and the list.
			for nameEnd > 1 && v.code[nameEnd-1] == ':' && v.code[nameEnd-2] == ':' {
				nameEnd -= 2
			}
		}
	}
	ns, name, ok := v.identBefore(nameEnd)
	if !ok || scanKeywords[name] {
		if generic == "" {
			return scanCall{}, false
		}
		// `a < b > (c)` is not a generic call after all.
		ns, name, ok = v.identBefore(open)
		if !ok || scanKeywords[name] {
			return scanCall{}, false
		}
		generic = ""
	}
	c := scanCall{Name: name, NameStart: ns, Open: open, Close: closeAt, Generic: strings.TrimSpace(generic),
		Prev: -1, Parent: -1, BlockOpen: -1, BlockClose: -1}
	c.RecvStart = v.chainStart(ns)
	// `new Name(` — the keyword is the word before the whole chain.
	if _, word, ok := v.identBefore(c.RecvStart); ok && word == "new" {
		c.New = true
	}
	c.Args = v.splitArgs(open+1, closeAt)
	// A trailing block on the same line as the closing parenthesis.
	j := closeAt + 1
	for j < len(v.code) && (v.code[j] == ' ' || v.code[j] == '\t') {
		j++
	}
	if v.lang == scanKotlin && j < len(v.code) && v.code[j] == '{' {
		if e, has := v.pair[j]; has {
			c.BlockOpen, c.BlockClose = j, e
		}
	}
	return c, true
}

// blockCallAt builds a Kotlin call written as `name { ... }`.
func (v *codeView) blockCallAt(brace int) (scanCall, bool) {
	end, has := v.pair[brace]
	if !has {
		return scanCall{}, false
	}
	at, generic := brace, ""
	if gs, body, ok := v.genericBefore(brace); ok { // get<Articles> { }
		at, generic = gs, body
	}
	ns, name, ok := v.identBefore(at)
	if !ok || scanKeywords[name] {
		return scanCall{}, false
	}
	// `fun name() {`, `class X {`, `-> {` and `= {` never reach here with an
	// identifier directly before the brace, except a declaration's own name.
	if _, word, ok := v.identBefore(ns); ok {
		switch word {
		case "class", "object", "interface", "fun", "enum", "package", "import", "is", "as":
			return scanCall{}, false
		}
	}
	nameEnd := ns + len(name)
	c := scanCall{Name: name, NameStart: ns, Open: nameEnd, Close: nameEnd, Prev: -1, Parent: -1,
		BlockOpen: brace, BlockClose: end, Generic: generic}
	c.RecvStart = v.chainStart(ns)
	return c, true
}

// chainStart walks a receiver chain backwards from a callee name: `a.b(x).c`
// and `web::scope("/p")\n    .service` both start at their first operand.
func (v *codeView) chainStart(nameStart int) int {
	if v.starts == nil {
		v.starts = map[int]int{}
	}
	start := v.followChain(nameStart)
	v.starts[nameStart] = start
	return start
}

func (v *codeView) followChain(nameStart int) int {
	code := v.code
	start := nameStart
	for {
		j := start
		for j > 0 && (code[j-1] == ' ' || code[j-1] == '\t' || code[j-1] == '\n' || code[j-1] == '\r') {
			j--
		}
		switch {
		case j > 0 && code[j-1] == '.':
			j--
			if j > 0 && (code[j-1] == '?' || code[j-1] == '!') {
				j--
				if j > 0 && code[j-1] == '!' {
					j--
				}
			}
		case j > 1 && code[j-1] == ':' && code[j-2] == ':':
			j -= 2
		default:
			return start
		}
		for j > 0 && (code[j-1] == ' ' || code[j-1] == '\t' || code[j-1] == '\n' || code[j-1] == '\r') {
			j--
		}
		// The operand: closing brackets back to their openers, then a name.
		k := j
		moved := false
		for k > 0 {
			c := code[k-1]
			if c == ')' || c == ']' || (c == '}' && v.lang == scanKotlin) {
				o, has := v.pair[k-1]
				if !has {
					break
				}
				k = o
				moved = true
				// The generic list and name of the call that owns the bracket.
				if gs, _, ok := v.genericBefore(k); ok && v.lang != scanGo {
					k = gs
					for k > 1 && code[k-1] == ':' && code[k-2] == ':' {
						k -= 2
					}
				}
				continue
			}
			if isIdentByte(c) {
				for k > 0 && isIdentByte(code[k-1]) {
					k--
				}
				moved = true
			}
			break
		}
		if !moved {
			return start
		}
		start = k
		if known, ok := v.starts[start]; ok {
			return known
		}
	}
}

// splitArgs splits the text between two offsets at its top-level commas.
func (v *codeView) splitArgs(from, to int) []scanArg {
	code := v.code
	var out []scanArg
	angle := 0
	useAngle := v.lang == scanCSharp || v.lang == scanRust || v.lang == scanJava || v.lang == scanKotlin
	start := from
	add := func(a, b int) {
		for a < b && (code[a] == ' ' || code[a] == '\t' || code[a] == '\n' || code[a] == '\r') {
			a++
		}
		for b > a && (code[b-1] == ' ' || code[b-1] == '\t' || code[b-1] == '\n' || code[b-1] == '\r') {
			b--
		}
		if a < b {
			out = append(out, scanArg{a, b})
		}
	}
	for i := from; i < to; i++ {
		switch c := code[i]; {
		case c == '(' || c == '[' || c == '{':
			if e, has := v.pair[i]; has && e < to {
				i = e
			}
		case useAngle && c == '<' && i > from && isIdentByte(code[i-1]):
			angle++
		case useAngle && c == '>' && angle > 0 && code[i-1] != '=' && code[i-1] != '-':
			angle--
		case c == ',' && angle == 0:
			add(start, i)
			start = i + 1
		}
	}
	add(start, to)
	return out
}

// funcLiteral reports whether an argument is a function literal: an arrow or
// function expression, a C# lambda or delegate, a Go func literal, a Rust
// closure or async block. A reference to a named function is not one.
func (v *codeView) funcLiteral(a scanArg) bool {
	s := strings.TrimSpace(v.code[a.Start:a.End])
	for _, kw := range []string{"async ", "static ", "move "} {
		for strings.HasPrefix(s, kw) {
			s = strings.TrimSpace(s[len(kw):])
		}
	}
	switch v.lang {
	case scanGo:
		return strings.HasPrefix(s, "func(") || strings.HasPrefix(s, "func (")
	case scanRust:
		return strings.HasPrefix(s, "|") || strings.HasPrefix(s, "{")
	case scanKotlin:
		return strings.HasPrefix(s, "{")
	}
	if strings.HasPrefix(s, "function") && (len(s) == 8 || !isIdentByte(s[8])) {
		return true
	}
	if strings.HasPrefix(s, "delegate") && v.lang == scanCSharp {
		return true
	}
	// An arrow: `(params) =>`, `name =>`, or a typed C# lambda
	// `Task<T> (params) =>`.
	arrow := strings.Index(s, "=>")
	if arrow < 0 {
		return false
	}
	head := strings.TrimSpace(s[:arrow])
	if head == "" {
		return false
	}
	if head[len(head)-1] == ')' {
		// The parameter list must be the last bracket group of the head, and
		// what precedes it (a C# return type) must hold no call.
		depth := 0
		for i := len(head) - 1; i >= 0; i-- {
			switch head[i] {
			case ')':
				depth++
			case '(':
				depth--
				if depth == 0 {
					pre := strings.TrimSpace(head[:i])
					if pre == "" {
						return true
					}
					if v.lang == scanJS {
						// `(a): T =>` keeps the parameters first; anything
						// before them is another expression.
						return false
					}
					return !strings.ContainsAny(pre, "(){};=")
				}
			}
		}
		return false
	}
	if i := strings.LastIndex(head, ")"); i >= 0 && v.lang == scanJS {
		// `(req, res): Promise<void> =>`
		return strings.HasPrefix(head, "(") && !strings.ContainsAny(head[i+1:], "(){};=,")
	}
	for i := 0; i < len(head); i++ {
		if !isIdentByte(head[i]) {
			return false
		}
	}
	return true
}

// inlineSpan is the 1-based line span of an argument, for a Route's
// InlineStart and InlineEnd.
func (v *codeView) inlineSpan(a scanArg) (start, end int) {
	return v.line(a.Start), v.line(a.End - 1)
}

// inlineAt is where a function-literal handler is written: its 1-based lines
// and its 0-based byte columns, the end one past its last byte, as the parser
// records a definition's extent.
type inlineAt struct{ startLine, endLine, startCol, endCol int }

// span is the extent of the bytes from start to end (exclusive).
func (v *codeView) span(start, end int) inlineAt {
	if end <= start {
		return inlineAt{}
	}
	sl, el := v.line(start), v.line(end-1)
	return inlineAt{startLine: sl, endLine: el, startCol: start - v.lines[sl-1], endCol: end - v.lines[el-1]}
}

// inlineSpanAt is inlineSpan with columns.
func (v *codeView) inlineSpanAt(a scanArg) inlineAt { return v.span(a.Start, a.End) }

// setInline records where a route's function-literal handler is written.
func (r *Route) setInline(in inlineAt) {
	r.InlineStart, r.InlineEnd, r.InlineStartCol, r.InlineEndCol = in.startLine, in.endLine, in.startCol, in.endCol
}

// chain returns the calls of the chain that ends at call i, first call first:
// for `web::scope("/api").service(a).service(b)` asked at the last `.service`,
// it is [scope, service(a), service(b)].
func (v *codeView) chain(i int) []int {
	var rev []int
	for j := i; j >= 0; j = v.calls[j].Prev {
		rev = append(rev, j)
		if len(rev) > 4096 {
			break
		}
	}
	for a, b := 0, len(rev)-1; a < b; a, b = a+1, b-1 {
		rev[a], rev[b] = rev[b], rev[a]
	}
	return rev
}

// chainRoot is the expression a chain starts from: the text before the first
// call's name, without the joining `.` or `::` (`router` for
// `router.route('/x').get(h)`, "" for `Router().use(...)`).
func (v *codeView) chainRoot(i int) string {
	ch := v.chain(i)
	if len(ch) == 0 {
		return ""
	}
	return v.recv(v.calls[ch[0]])
}

// lastPathIdent is the final identifier of a qualified name: `feed` for
// `listing::feed`, `h.Get` -> `Get`, `Ctl::index` -> `index`.
func lastPathIdent(s string) string {
	s = strings.TrimSpace(s)
	end := len(s)
	for end > 0 && !isIdentByte(s[end-1]) {
		end--
	}
	start := end
	for start > 0 && isIdentByte(s[start-1]) {
		start--
	}
	return s[start:end]
}
