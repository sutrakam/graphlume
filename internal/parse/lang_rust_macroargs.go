package parse

import (
	"math"
	"sort"

	ts "github.com/odvcencio/gotreesitter"
)

// # Calls written inside a macro's arguments
//
// The Rust grammar reads what a macro is given as a token tree, not as
// expressions: `assert_eq!(total(&cart), 3)` holds no call node, so the call
// of total had no reference and nothing found it as a caller. Tests are
// written almost entirely inside assert macros, and `vec![Item::new(1)]`,
// `println!("{}", report())` and `format!(...)` are everywhere else.
//
// For the macros whose arguments are expressions — the standard assertion,
// formatting and collection macros, and the logging ones written the same
// way — the token tree is read for call shapes: a name followed by `(`,
// optionally by a turbofish first (`parse::<u32>(`), with the receiver it is
// written on (`x.f(`, `a::B::f(`, `self.f(`). Each becomes a reference.call
// tag spanning the receiver, the name and the arguments, exactly the span a
// call node outside a macro has, so the receiver shape is read the same way
// (shape.go) and the resolver binds it by the same rules, at no higher tier
// than the same call written outside the macro.
//
// A macro not in the list is left alone: its tokens may be a language of its
// own (an HTML template, SQL), where `name(` is no Rust call. Strings, chars
// and comments are skipped, and so is a nested macro's name (`vec!` inside an
// assert is read when its own tag is, if the grammar tags it, and otherwise
// its arguments are read as part of the outer one).

// rustExpressionMacros are the macros whose arguments are Rust expressions.
var rustExpressionMacros = map[string]bool{
	"assert": true, "assert_eq": true, "assert_ne": true,
	"debug_assert": true, "debug_assert_eq": true, "debug_assert_ne": true,
	"println": true, "print": true, "eprintln": true, "eprint": true,
	"format": true, "format_args": true, "write": true, "writeln": true,
	"panic": true, "unreachable": true, "todo": true, "unimplemented": true,
	"vec": true, "dbg": true, "matches": true,
	"anyhow": true, "bail": true, "ensure": true,
	"info": true, "warn": true, "error": true, "debug": true, "trace": true,
}

// rustKeywords cannot be the name of a call.
var rustKeywords = map[string]bool{
	"if": true, "while": true, "match": true, "for": true, "loop": true, "return": true,
	"in": true, "as": true, "move": true, "async": true, "await": true, "fn": true,
	"let": true, "mut": true, "ref": true, "where": true, "impl": true, "dyn": true,
	"else": true, "break": true, "continue": true, "unsafe": true, "const": true,
	"static": true, "struct": true, "enum": true, "type": true, "use": true, "mod": true,
}

func init() {
	tagAdjusters["rust"] = rustMacroArgumentCalls
}

// rustMacroArgumentCalls adds a reference.call tag for every call shape in the
// arguments of an expression macro.
func rustMacroArgumentCalls(src []byte, tags []ts.Tag) []ts.Tag {
	var added []ts.Tag
	seen := map[int]bool{}
	for _, t := range tags {
		if isCallTag(t.Kind) {
			seen[int(t.NameRange.StartByte)] = true
		}
	}
	lines := newLineIndex(src)
	for _, t := range tags {
		if t.Kind != "reference.call.macro" || !rustExpressionMacros[t.Name] {
			continue
		}
		start, end := int(t.NameRange.EndByte), int(t.Range.EndByte)
		if start < 0 || end > len(src) || start >= end {
			continue
		}
		for _, c := range rustCallsIn(src, start, end) {
			if seen[c.nameStart] {
				continue
			}
			seen[c.nameStart] = true
			added = append(added, ts.Tag{
				Kind:      "reference.call",
				Name:      string(src[c.nameStart:c.nameEnd]),
				Range:     lines.rangeOf(c.start, c.end),
				NameRange: lines.rangeOf(c.nameStart, c.nameEnd),
			})
		}
	}
	if len(added) == 0 {
		return tags
	}
	out := append(append(make([]ts.Tag, 0, len(tags)+len(added)), tags...), added...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Range.StartByte < out[j].Range.StartByte })
	return out
}

// rustMacroCall is one call shape found in a token tree: the span from its
// receiver to its closing parenthesis, and its name.
type rustMacroCall struct {
	start, nameStart, nameEnd, end int
}

// rustCallsIn finds the call shapes in src[from:to].
func rustCallsIn(src []byte, from, to int) []rustMacroCall {
	var out []rustMacroCall
	for i := from; i < to; {
		c := src[i]
		switch {
		case c == '/' && i+1 < to && src[i+1] == '/':
			for i < to && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < to && src[i+1] == '*':
			i += 2
			for i+1 < to && (src[i] != '*' || src[i+1] != '/') {
				i++
			}
			i += 2
		case c == '"':
			i = skipRustString(src, i+1, to, 0)
		case c == 'r' && i+1 < to && (src[i+1] == '"' || src[i+1] == '#') && (i == from || !isWordByte(src[i-1])):
			j, hashes := i+1, 0
			for j < to && src[j] == '#' {
				j, hashes = j+1, hashes+1
			}
			if j < to && src[j] == '"' {
				i = skipRustString(src, j+1, to, hashes)
			} else {
				i = j
			}
		case c == 'b' && i+1 < to && src[i+1] == '"' && (i == from || !isWordByte(src[i-1])):
			i = skipRustString(src, i+2, to, 0)
		case c == '\'':
			// A char literal ('a', '\n', '\u{1F600}') or a lifetime ('a).
			j := i + 1
			if j < to && src[j] == '\\' {
				j += 2
			} else {
				j++
			}
			for j < to && j < i+12 && src[j] != '\'' && src[j] != '\n' && (src[j] == '{' || src[j] == '}' || isWordByte(src[j])) {
				j++
			}
			if j < to && src[j] == '\'' {
				i = j + 1
			} else {
				i++
			}
		case isWordByte(c) && (c < '0' || c > '9') && (i == from || !isWordByte(src[i-1])):
			j := i
			for j < to && isWordByte(src[j]) {
				j++
			}
			if call, ok := rustCallAt(src, from, i, j, to); ok {
				out = append(out, call)
			}
			i = j
		default:
			i++
		}
	}
	return out
}

// skipRustString returns the position after a string body that starts at i
// and is closed by `"` followed by hashes `#`.
func skipRustString(src []byte, i, to, hashes int) int {
	for i < to {
		switch {
		case src[i] == '\\' && hashes == 0:
			i += 2
		case src[i] == '"':
			j, n := i+1, 0
			for j < to && n < hashes && src[j] == '#' {
				j, n = j+1, n+1
			}
			if n == hashes {
				return j
			}
			i = j
		default:
			i++
		}
	}
	return to
}

// rustCallAt reports whether the word src[ns:ne] is the name of a call, and
// its span.
func rustCallAt(src []byte, from, ns, ne, to int) (rustMacroCall, bool) {
	if rustKeywords[string(src[ns:ne])] {
		return rustMacroCall{}, false
	}
	j := skipSpace(src, ne, to)
	// A turbofish: `parse::<u32>(`.
	if j+2 < to && src[j] == ':' && src[j+1] == ':' && src[j+2] == '<' {
		depth := 0
		k := j + 2
		for ; k < to; k++ {
			if src[k] == '<' {
				depth++
			} else if src[k] == '>' {
				depth--
				if depth == 0 {
					break
				}
			} else if src[k] == ';' || src[k] == '{' || src[k] == '(' {
				return rustMacroCall{}, false
			}
		}
		if k >= to {
			return rustMacroCall{}, false
		}
		j = skipSpace(src, k+1, to)
	}
	if j >= to || src[j] != '(' {
		return rustMacroCall{}, false
	}
	// `fn name(` declares, and a closing parenthesis must exist.
	if p := rustWordBefore(src, from, ns); p == "fn" {
		return rustMacroCall{}, false
	}
	end := matchingParen(src, j, to)
	if end < 0 {
		return rustMacroCall{}, false
	}
	return rustMacroCall{start: rustReceiverStart(src, from, ns), nameStart: ns, nameEnd: ne, end: end + 1}, true
}

// rustReceiverStart walks back from a call's name over the receiver it is
// written on: names joined by `.` or `::`. A receiver that is itself an
// expression (`f().g(`, `xs[0].g(`) keeps the operator and the one byte
// before it, which the shape reads as an expression with no name.
func rustReceiverStart(src []byte, from, ns int) int {
	start := ns
	for {
		k := start
		for k > from && (src[k-1] == ' ' || src[k-1] == '\t') {
			k--
		}
		op := 0
		switch {
		case k-1 >= from && src[k-1] == '.' && (k-2 < from || src[k-2] != '.'):
			op = 1
		case k-2 >= from && src[k-2] == ':' && src[k-1] == ':':
			op = 2
		}
		if op == 0 {
			return start
		}
		m := k - op
		for m > from && (src[m-1] == ' ' || src[m-1] == '\t') {
			m--
		}
		w := m
		for w > from && isWordByte(src[w-1]) {
			w--
		}
		if w == m {
			if m > from {
				// `f().g(`: the expression's last byte, then the operator.
				return m - 1
			}
			return start
		}
		start = w
	}
}

// rustWordBefore is the word that ends just before position at, spaces aside.
func rustWordBefore(src []byte, from, at int) string {
	k := at
	for k > from && (src[k-1] == ' ' || src[k-1] == '\t' || src[k-1] == '\n') {
		k--
	}
	w := k
	for w > from && isWordByte(src[w-1]) {
		w--
	}
	return string(src[w:k])
}

func skipSpace(src []byte, i, to int) int {
	for i < to && (src[i] == ' ' || src[i] == '\t' || src[i] == '\n' || src[i] == '\r') {
		i++
	}
	return i
}

// matchingParen is the position of the parenthesis that closes the one at
// open, or -1. Strings inside are skipped.
func matchingParen(src []byte, open, to int) int {
	depth := 0
	for i := open; i < to; i++ {
		switch src[i] {
		case '"':
			i = skipRustString(src, i+1, to, 0) - 1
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

// lineIndex turns byte offsets into tree-sitter points.
type lineIndex struct{ starts []int }

func newLineIndex(src []byte) lineIndex {
	starts := []int{0}
	for i, c := range src {
		if c == '\n' {
			starts = append(starts, i+1)
		}
	}
	return lineIndex{starts: starts}
}

func (l lineIndex) point(off int) ts.Point {
	row := sort.SearchInts(l.starts, off+1) - 1
	return ts.Point{Row: clampU32(row), Column: clampU32(off - l.starts[row])}
}

func (l lineIndex) rangeOf(from, to int) ts.Range {
	return ts.Range{StartByte: clampU32(from), EndByte: clampU32(to), StartPoint: l.point(from), EndPoint: l.point(to)}
}

// clampU32 is an offset as tree-sitter stores it. Offsets come from a source
// tree-sitter already read, so they fit; the clamp is for the type.
func clampU32(v int) uint32 {
	if v < 0 {
		return 0
	}
	if v > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(v)
}
