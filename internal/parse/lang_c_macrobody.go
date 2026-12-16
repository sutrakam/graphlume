package parse

import (
	"sort"
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// # What a macro stands for
//
// A test written with Unity, CMock or any assertion header is a list of
// macros: `EXPECT_ABORT_BEGIN`, `TEST_ASSERT_EQUAL_PTR(a, b)`,
// `VERIFY_FAILS_END`. The compiler replaces each with its body, and the calls
// in the body (`startPutcharSpy()`, `UnityPrint(...)`) are made by the
// function that wrote the macro. The grammar keeps a macro's body as one block
// of text, so no call in it was a reference; and a name written alone, as an
// object-like macro is, was no reference either. 61 of the 142 caller edges
// that three other tools found and GraphLume did not, on cJSON's tests, were
// these: a test reached `UnityPrint` and `endPutcharSpy` only through macros.
//
// Two things are added to the tags of a C file.
//
//   - A call in the body of a function-like macro is a reference made by the
//     macro, which is a function of the index (lang_c.go). `ASSERT_EQ_INT`
//     calls `ASSERT_EQ`, and that calls `AssertNum`. Only function-like macros:
//     an object-like macro is no symbol, so a reference in its body would
//     belong to the file.
//   - A use of a macro defined in the same file is a reference, made by the
//     function it is written in, to everything the macro's body calls, through
//     the other macros of the file the body uses in turn. A function-like macro
//     is used where it is called; an object-like one wherever its name stands
//     as an expression. Its own name keeps the reference the call query gives
//     it; the macros the body calls on its way are references too, so that the
//     chain is visible.
//
// A body is read as text, not parsed: it is a fragment (`} endSpy();`), and
// the grammar would reject it. A call is a name followed by `(` that no
// declaration, member access, keyword or parameter of the macro explains. A
// name the scan is wrong about binds to nothing, or to a function that is
// really of that name, as any call does.
//
// Macros of another file are not followed: a macro written in a header and
// used in a source file needs the resolver, which has the other file.

func init() {
	sourceTagAdders["c"] = cMacroBodies
}

// cMacro is a `#define` of the file.
type cMacro struct {
	name     string
	function bool            // function-like: written `NAME(`
	calls    []string        // names the body calls, in order
	uses     map[string]bool // names the body mentions other than as calls
}

// cMacroKeywords are the words that look like a call in a body and are not.
var cMacroKeywords = map[string]bool{
	"if": true, "else": true, "while": true, "for": true, "do": true, "switch": true, "case": true,
	"return": true, "goto": true, "sizeof": true, "typeof": true, "__typeof__": true, "defined": true,
	"__attribute__": true, "__asm__": true, "asm": true, "_Alignof": true, "alignof": true,
	"_Static_assert": true, "static_assert": true, "_Generic": true, "__extension__": true,
	"__VA_ARGS__": true, "__declspec": true, "typeof_unqual": true,
}

// cStatementWords may stand in front of a call in a body; any other word in
// front of `name(` makes it a declaration (`int name(`, `Type name(`).
var cStatementWords = map[string]bool{"return": true, "else": true, "do": true, "case": true, "goto": true}

type cMacroTok struct {
	text       string // empty unless the scan was asked for text
	start, end int    // byte offsets in the file
	word       bool
}

// cMacroTokens splits a macro body into words and punctuation, leaving out
// whitespace, comments, line continuations and the contents of strings and
// characters (a string is one token, so that a name inside is no call).
func cMacroTokens(src []byte, from, to int, withText bool) []cMacroTok {
	text := func(a, b int) string {
		if !withText {
			return ""
		}
		return string(src[a:b])
	}
	var out []cMacroTok
	isWord := func(c byte) bool {
		return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
	}
	for i := from; i < to; {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			i++
		case c == '\\' && i+1 < to && (src[i+1] == '\n' || src[i+1] == '\r'):
			i += 2
		case c == '/' && i+1 < to && src[i+1] == '*':
			j := i + 2
			for j+1 < to && (src[j] != '*' || src[j+1] != '/') {
				j++
			}
			i = j + 2
		case c == '/' && i+1 < to && src[i+1] == '/':
			for i < to && src[i] != '\n' {
				i++
			}
		case c == '"' || c == '\'':
			j := i + 1
			for j < to && src[j] != c {
				if src[j] == '\\' {
					j++
				}
				j++
			}
			if j > to {
				j = to
			}
			out = append(out, cMacroTok{text: text(i, min(j+1, to)), start: i, end: min(j+1, to)})
			i = j + 1
		case isWord(c):
			j := i
			for j < to && isWord(src[j]) {
				j++
			}
			out = append(out, cMacroTok{text: text(i, j), start: i, end: j, word: c < '0' || c > '9'})
			i = j
		default:
			n := 1
			if i+1 < to {
				switch two := string(src[i : i+2]); two {
				case "->", "##", "::", "&&", "||", "==", "!=", "<=", ">=", "<<", ">>", "++", "--":
					n = 2
				}
			}
			out = append(out, cMacroTok{text: text(i, i+n), start: i, end: i + n})
			i += n
		}
	}
	return out
}

// cMacroEnd is the offset where the directive that a body starts at ends: the
// first newline that is not continued, outside comments and literals.
func cMacroEnd(src []byte, from int) int {
	for i := from; i < len(src); i++ {
		switch c := src[i]; {
		case c == '\\' && i+1 < len(src):
			i++
			if src[i] == '\r' && i+1 < len(src) && src[i+1] == '\n' {
				i++
			}
		case c == '\n':
			return i
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			i += 2
			for i+1 < len(src) && (src[i] != '*' || src[i+1] != '/') {
				i++
			}
			i++
		case c == '"' || c == '\'':
			i++
			for i < len(src) && src[i] != c && src[i] != '\n' {
				if src[i] == '\\' {
					i++
				}
				i++
			}
		}
	}
	return len(src)
}

// cMacroCallsIn returns the calls made in a macro body: the byte offset and the
// name of each.
func cMacroCallsIn(toks []cMacroTok, params map[string]bool, self string) (calls []cMacroTok, uses map[string]bool) {
	uses = map[string]bool{}
	for i, t := range toks {
		if !t.word || cMacroKeywords[t.text] || params[t.text] {
			continue
		}
		var prev string
		if i > 0 {
			prev = toks[i-1].text
		}
		if prev == "." || prev == "->" || prev == "##" || prev == "#" || prev == "::" {
			continue
		}
		if i+1 < len(toks) && toks[i+1].text == "##" {
			continue
		}
		if i+1 >= len(toks) || toks[i+1].text != "(" {
			if t.text != self {
				uses[t.text] = true
			}
			continue
		}
		if t.text == self {
			continue
		}
		// A word in front is a type: this declares a function or a variable.
		decl := false
		if i > 0 && toks[i-1].word && !cStatementWords[prev] {
			decl = true
		}
		if prev == "*" || prev == "&" {
			// `int *name(`: look back through the stars.
			j := i - 1
			for j >= 0 && (toks[j].text == "*" || toks[j].text == "&") {
				j--
			}
			if j >= 0 && toks[j].word && !cStatementWords[toks[j].text] && !cMacroKeywords[toks[j].text] {
				decl = true
			}
		}
		if decl {
			continue
		}
		calls = append(calls, t)
	}
	return calls, uses
}

type cMacroPass struct {
	lang    *ts.Language
	src     []byte
	macros  map[string]*cMacro
	lines   []int // byte offset of the start of each line
	out     []ts.Tag
	reached map[string][]string
}

func cMacroBodies(root *ts.Node, lang *ts.Language, src []byte, tags []ts.Tag) []ts.Tag {
	// src is the file as written; the tree may be of a masked copy of the same
	// length.
	w := &cMacroPass{lang: lang, src: src, macros: map[string]*cMacro{}, reached: map[string][]string{}}
	w.collect(root)
	if len(w.macros) == 0 {
		return tags
	}
	w.use(root)
	if len(w.out) == 0 {
		return tags
	}
	seen := map[[2]uint32]map[string]bool{}
	for _, t := range tags {
		if isCallTag(t.Kind) {
			k := [2]uint32{t.NameRange.StartByte, t.NameRange.EndByte}
			if seen[k] == nil {
				seen[k] = map[string]bool{}
			}
			seen[k][t.Name] = true
		}
	}
	out := make([]ts.Tag, 0, len(tags)+len(w.out))
	out = append(out, tags...)
	for _, t := range w.out {
		k := [2]uint32{t.NameRange.StartByte, t.NameRange.EndByte}
		if seen[k][t.Name] {
			continue
		}
		if seen[k] == nil {
			seen[k] = map[string]bool{}
		}
		seen[k][t.Name] = true
		out = append(out, t)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Range.StartByte < out[j].Range.StartByte })
	return out
}

// collect reads every #define of the file, wherever it is, and records the
// calls of each function-like macro's body as references made by the macro.
func (w *cMacroPass) collect(n *ts.Node) {
	switch ty := n.Type(w.lang); ty {
	case "preproc_def", "preproc_function_def":
		w.define(n, ty == "preproc_function_def")
		return
	}
	for i := 0; i < n.NamedChildCount(); i++ {
		w.collect(n.NamedChild(i))
	}
}

func (w *cMacroPass) define(n *ts.Node, function bool) {
	name := n.ChildByFieldName("name", w.lang)
	value := n.ChildByFieldName("value", w.lang)
	if name == nil || value == nil {
		return
	}
	params := map[string]bool{}
	if function {
		if p := n.ChildByFieldName("parameters", w.lang); p != nil {
			for i := 0; i < p.NamedChildCount(); i++ {
				params[p.NamedChild(i).Text(w.src)] = true
			}
			if strings.Contains(p.Text(w.src), "...") {
				params["__VA_ARGS__"] = true
			}
		}
	}
	nm := name.Text(w.src)
	// The grammar ends a body at a comment inside it; the preprocessor does not.
	toks := cMacroTokens(w.src, int(value.StartByte()), cMacroEnd(w.src, int(value.StartByte())), true)
	calls, uses := cMacroCallsIn(toks, params, nm)
	m := w.macros[nm]
	if m == nil {
		m = &cMacro{name: nm, function: function, uses: map[string]bool{}}
		w.macros[nm] = m
	}
	for _, c := range calls {
		m.calls = append(m.calls, c.text)
		// The macro is the caller only inside the span the grammar gives it.
		if function && c.start < int(n.EndByte()) {
			w.out = append(w.out, w.tag(c.text, c.start, c.start+len(c.text)))
		}
	}
	for u := range uses {
		m.uses[u] = true
	}
}

// expand returns what a use of the macro calls, through the macros it uses, in
// the order the bodies write them.
func (w *cMacroPass) expand(name string) []string {
	if got, ok := w.reached[name]; ok {
		return got
	}
	var out []string
	seen := map[string]bool{name: true}
	var walk func(m *cMacro, depth int)
	walk = func(m *cMacro, depth int) {
		if depth > 8 {
			return
		}
		add := func(c string) {
			// An object-like macro is no symbol: nothing to bind to.
			if mm := w.macros[c]; mm != nil && !mm.function {
				return
			}
			if !contains(out, c) {
				out = append(out, c)
			}
		}
		for _, c := range m.calls {
			add(c)
			if next := w.macros[c]; next != nil && !seen[c] {
				seen[c] = true
				walk(next, depth+1)
			}
		}
		uses := make([]string, 0, len(m.uses))
		for u := range m.uses {
			uses = append(uses, u)
		}
		sort.Strings(uses)
		for _, u := range uses {
			if next := w.macros[u]; next != nil && !next.function && !seen[u] {
				seen[u] = true
				walk(next, depth+1)
			}
		}
	}
	if m := w.macros[name]; m != nil {
		walk(m, 0)
	}
	if len(out) > 64 {
		out = out[:64]
	}
	w.reached[name] = out
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// use finds each function body and records, for each use of a macro in it, the
// calls the macro stands for. The text is read, not the tree: a mask may have
// blanked the name of a macro the grammar did not know, and the grammar reads
// `BEGIN call(x);` as a declaration of `call`.
func (w *cMacroPass) use(n *ts.Node) {
	switch n.Type(w.lang) {
	case "preproc_def", "preproc_function_def", "preproc_include", "preproc_call":
		return
	case "function_definition":
		if b := n.ChildByFieldName("body", w.lang); b != nil {
			w.body(int(b.StartByte()), int(b.EndByte()))
		}
		return
	}
	for i := 0; i < n.NamedChildCount(); i++ {
		w.use(n.NamedChild(i))
	}
}

// body reads the tokens of a function body for uses of macros. It compares
// bytes in place: a function body is most of a file, and a string per word
// was most of the cost of this pass.
func (w *cMacroPass) body(from, to int) {
	toks := cMacroTokens(w.src, from, to, false)
	is := func(t cMacroTok, s string) bool { return string(w.src[t.start:t.end]) == s }
	directive := false
	for i, t := range toks {
		if w.firstOnLine(t.start) {
			directive = is(t, "#")
		}
		if directive || !t.word {
			continue
		}
		m := w.macros[string(w.src[t.start:t.end])]
		if m == nil {
			continue
		}
		if i > 0 {
			if p := toks[i-1]; is(p, ".") || is(p, "->") || is(p, "#") || is(p, "##") || is(p, "::") {
				continue
			}
		}
		if m.function && (i+1 >= len(toks) || !is(toks[i+1], "(")) {
			// A function-like macro is used where it is called.
			continue
		}
		at := w.rangeOf(t.start, t.end)
		for _, name := range w.expand(m.name) {
			w.out = append(w.out, w.tagAt(name, at))
		}
	}
}

// firstOnLine reports whether only blanks stand between the start of the line
// and off, a continued line not being a new one.
func (w *cMacroPass) firstOnLine(off int) bool {
	j := off - 1
	for j >= 0 && (w.src[j] == ' ' || w.src[j] == '\t') {
		j--
	}
	if j < 0 {
		return true
	}
	if w.src[j] == '\r' {
		j--
	}
	return j < 0 || (w.src[j] == '\n' && (j == 0 || w.src[j-1] != '\\'))
}

// tag is a call reference to name at the bytes [from, to) of the file.
func (w *cMacroPass) tag(name string, from, to int) ts.Tag {
	return w.tagAt(name, w.rangeOf(from, to))
}

func (w *cMacroPass) rangeOf(from, to int) ts.Range {
	return ts.Range{
		StartByte: uint32(from), EndByte: uint32(to), //nolint:gosec // G115: offsets inside a source under the parse size limit, far below 4 GiB
		StartPoint: w.point(from), EndPoint: w.point(to),
	}
}

func (w *cMacroPass) tagAt(name string, r ts.Range) ts.Tag {
	return ts.Tag{Kind: rubyBareKind, Name: name, Range: r, NameRange: r}
}

// point is the row and column of a byte offset.
func (w *cMacroPass) point(off int) ts.Point {
	if w.lines == nil {
		w.lines = []int{0}
		for i, c := range w.src {
			if c == '\n' {
				w.lines = append(w.lines, i+1)
			}
		}
	}
	row := sort.Search(len(w.lines), func(i int) bool { return w.lines[i] > off }) - 1
	return ts.Point{Row: uint32(row), Column: uint32(off - w.lines[row])} //nolint:gosec // G115: off is inside a source under the parse size limit, far below 4 GiB
}
