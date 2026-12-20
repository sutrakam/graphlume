package parse

import (
	"strings"

	ts "github.com/odvcencio/gotreesitter"
)

// Python `@overload`.
//
//	@overload
//	def convert_type(ty: None) -> str: ...
//	@overload
//	def convert_type(ty: int) -> int: ...
//	def convert_type(ty): ...
//
// is one function with three signatures declared above its implementation. Each
// stub was a definition of its own, so a function with three stubs was four
// definitions of one name and every lookup of it was ambiguous (click's
// convert_type). A stub is folded into the definition that follows it, see
// registerStubFold: the symbol starts at the first stub and ends at the
// implementation, and has no single parameter count.
//
// A stub is a function decorated `@overload`, `@typing.overload` or through any
// other module name (`@t.overload`). Any other decorator leaves the function a
// definition of its own, so a property getter and its `@x.setter` stay two.
func init() {
	registerStubFold("python", pythonOverloadStub)
	definitionRefiners["python"] = memberMethods("python")
}

func pythonOverloadStub(name *ts.Node, lang *ts.Language, src []byte) bool {
	fn := name.Parent()
	if fn == nil || fn.Type(lang) != "function_definition" {
		return false
	}
	deco := fn.Parent()
	if deco == nil || deco.Type(lang) != "decorated_definition" {
		return false
	}
	for _, c := range deco.Children() {
		if c == nil || c.Type(lang) != "decorator" {
			continue
		}
		text := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(c.Text(src)), "@"))
		if text == "overload" || strings.HasSuffix(text, ".overload") {
			return true
		}
	}
	return false
}

// minBlankedCommentRun is how many consecutive comment-only lines a Python
// file needs before they are blanked out of the parse. A comment is trivia to
// the grammar, but a file with thousands of them in a row (a vendored licence
// table, a commented-out data block) took the parser longer than its budget
// and was recorded as partial with no symbols at all.
const minBlankedCommentRun = 256

// blankCommentRuns returns src with the text of every run of at least
// minBlankedCommentRun comment-only lines replaced by spaces, and true. The
// line breaks stay, and so does the length, so every line and column of the
// code is where the file has it. It returns src and false when there is no
// such run, or when the scan cannot tell a comment from a string: a line
// inside a triple-quoted or a backslash-continued string is never a comment.
func blankCommentRuns(src []byte) ([]byte, bool) {
	type span struct{ start, end int }
	var runs []span
	runStart, runEnd, runLines := -1, 0, 0
	flush := func() {
		if runLines >= minBlankedCommentRun {
			runs = append(runs, span{runStart, runEnd})
		}
		runStart, runLines = -1, 0
	}

	n := len(src)
	var triple byte // the quote of the triple-quoted string being read, or 0
	for i := 0; i < n; {
		// i is at the start of a line, outside any string.
		j := i
		for j < n && (src[j] == ' ' || src[j] == '\t' || src[j] == '\f') {
			j++
		}
		if triple == 0 && j < n && src[j] == '#' {
			e := j
			for e < n && src[e] != '\n' && src[e] != '\r' {
				e++
			}
			if runStart < 0 {
				runStart = i
			}
			runEnd = e
			runLines++
			i = e
			if i < n && src[i] == '\r' {
				i++
			}
			if i < n && src[i] == '\n' {
				i++
			}
			continue
		}
		if triple == 0 && j < n && (src[j] == '\n' || src[j] == '\r') {
			// A blank line neither continues nor ends a run of comments.
			i = j
			if src[i] == '\r' {
				i++
			}
			if i < n && src[i] == '\n' {
				i++
			}
			continue
		}
		flush()
		// Walk this line's code to find out which state the next one starts in.
		var quote byte
		k := i
		for k < n && src[k] != '\n' && (quote != 0 || triple != 0 || src[k] != '#') {
			c := src[k]
			switch {
			case c == '\\':
				k++ // the escaped byte
			case triple != 0:
				if c == triple && k+2 < n && src[k+1] == triple && src[k+2] == triple {
					triple = 0
					k += 2
				}
			case quote != 0:
				if c == quote {
					quote = 0
				}
			case c == '"' || c == '\'':
				if k+2 < n && src[k+1] == c && src[k+2] == c {
					triple = c
					k += 2
				} else {
					quote = c
				}
			}
			k++
		}
		if quote != 0 && triple == 0 {
			// A single-quoted string that runs to the end of the line either
			// continues behind a backslash or is a syntax error; neither is
			// a place to decide what is a comment.
			return src, false
		}
		for k < n && src[k] != '\n' {
			k++
		}
		if k < n {
			k++
		}
		i = k
	}
	flush()
	if triple != 0 || len(runs) == 0 {
		return src, false
	}
	out := make([]byte, n)
	copy(out, src)
	for _, r := range runs {
		for p := r.start; p < r.end; p++ {
			if out[p] != '\n' && out[p] != '\r' {
				out[p] = ' '
			}
		}
	}
	return out, true
}
