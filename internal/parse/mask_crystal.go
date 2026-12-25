package parse

import (
	"bytes"
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// Crystal's macros. The grammar has no node for any of it: `macro f(x) ... end`
// reads as a call and leaves an `end` that closes the class around it, so the
// methods after it were lost, and a `{% if %}` in a class ends the class.
//
// crystalWithoutMacros overwrites, before the parse:
//
//   - `macro ... end` and `lib ... end` as a whole: one is a template of code and
//     the other the declarations of a C library, and neither is a definition here;
//   - a macro tag, `{% if flag?(:linux) %}`: what stands between the tags stays, so
//     the definitions of every branch are read;
//   - an interpolation, `{{name.id}}`, with a name of the same length, so that the
//     code around it still parses. What it names is not known, so a definition
//     or a call with one in its name is dropped (crystalWrittenNames).
func crystalWithoutMacros(src []byte) []byte {
	if !bytes.Contains(src, []byte("macro")) && !bytes.Contains(src, []byte("lib ")) &&
		!bytes.Contains(src, []byte("{%")) && !bytes.Contains(src, []byte("{{")) {
		return src
	}
	out := bytes.Clone(src)
	word := ""    // the last word, on this line
	line := 0     // where the line of i starts
	text := -1    // and where its text does, once looked for
	unended := -1 // the deepest indent known to have no `end` below
	for i, seen := 0, 0; i < len(src); {
		if last := bytes.LastIndexByte(src[seen:i], '\n'); last >= 0 {
			line, text = seen+last+1, -1
		}
		seen = i
		c := src[i]
		switch {
		case c == '\n':
			word = ""
			i++
		case c == '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '"' || c == '\'' || c == '`':
			i = skipQuoted(src, i)
		case c == '{' && crystalMacroTag(src[i:]):
			end := bytes.Index(src[i:], []byte("%}"))
			if end < 0 {
				return out
			}
			blankKeepingLines(out[i : i+end+2])
			i += end + 2
		case c == '{' && i+1 < len(src) && src[i+1] == '{':
			end := crystalInterpolationEnd(src, i)
			if end < 0 {
				return out
			}
			fill := byte('x')
			switch word {
			case "class", "struct", "module", "enum", "annotation", "alias":
				fill = 'X'
			}
			for ; i < end && src[i] != '\n' && src[i] != '\r'; i++ {
				out[i] = fill
			}
			blankKeepingLines(out[i:end])
			i = end
		case isIdentStart(c):
			start := i
			for i < len(src) && isIdentByte(src[i]) {
				i++
			}
			first := word == "" || word == "private" || word == "protected"
			word = string(src[start:i])
			if !first || word != "macro" && word != "lib" || i >= len(src) || src[i] != ' ' {
				continue
			}
			if named := nextWord(src, i); named == "" || word == "lib" && (named[0] < 'A' || named[0] > 'Z') {
				continue
			}
			if text < 0 {
				text = line
				for src[text] == ' ' || src[text] == '\t' || src[text] == '\r' {
					text++
				}
			}
			if before := bytes.TrimRight(src[text:start], " \t\r"); len(before) > 0 && string(before) != "private" && string(before) != "protected" {
				continue
			}
			end, indent := crystalEnd(src, line, start, unended)
			if end < 0 {
				unended = max(unended, indent)
				continue
			}
			blankKeepingLines(out[line:end])
			i = end
		default:
			i++
		}
	}
	return out
}

// crystalMacroTag reports whether text starting with a brace is a macro tag:
// `{%` and a space or a keyword. `{%w(a b), 1}` is a tuple.
func crystalMacroTag(text []byte) bool {
	if len(text) < 3 || text[1] != '%' {
		return false
	}
	if text[2] == ' ' || text[2] == '\n' || text[2] == '\r' || text[2] == '\t' {
		return true
	}
	switch nextWord(text, 2) {
	case "if", "unless", "for", "begin", "end", "else", "elsif", "verbatim":
		return true
	}
	return false
}

// crystalInterpolationEnd is the offset after the `}}` that closes the `{{` at i,
// or -1.
func crystalInterpolationEnd(src []byte, i int) int {
	depth := 0
	for ; i < len(src); i++ {
		switch src[i] {
		case '"':
			i = skipQuoted(src, i) - 1
		case '{':
			depth++
		case '}':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

// crystalEnd is the offset after the `end` that closes a block whose keyword is
// at start of the line beginning at line: the one that ends the same line, or the
// first on a line indented no deeper. The inside of a macro is not Crystal, so
// its own keywords cannot be counted. -1 when there is none, which is known
// without a look at the lines below for an indent of unended or less. indent is
// the block's own.
func crystalEnd(src []byte, line, start, unended int) (end, indent int) {
	for line+indent < start && (src[line+indent] == ' ' || src[line+indent] == '\t') {
		indent++
	}
	for at, first := line, true; at < len(src); first = false {
		eol := len(src)
		if i := bytes.IndexByte(src[at:], '\n'); i >= 0 {
			eol = at + i
		}
		text := bytes.TrimRight(src[at:eol], " \t\r")
		if first {
			if n := len(text); n > 4 && string(text[n-3:]) == "end" && !isIdentByte(text[n-4]) {
				return at + n, indent
			}
		} else {
			t := bytes.TrimLeft(text, " \t")
			if depth := len(text) - len(t); depth <= indent && bytes.HasPrefix(t, []byte("end")) && (len(t) == 3 || !isIdentByte(t[3])) {
				return at + depth + 3, indent
			}
		}
		if first && indent <= unended {
			break
		}
		at = eol + 1
	}
	return -1, indent
}

// crystalWrittenNames drops what is named by an interpolation.
func crystalWrittenNames(_ []byte, tags []ts.Tag) []ts.Tag {
	kept := tags[:0]
	for _, t := range tags {
		if !strings.Contains(t.Name, "{") {
			kept = append(kept, t)
		}
	}
	return kept
}
