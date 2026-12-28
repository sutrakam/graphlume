package analyze

import (
	"path"
	"strings"
)

// String forms that belong to one language.
//
// stringLiterals reads the quotes every language shares and ends a quoted
// string at its line's end, because an apostrophe in a comment would
// otherwise swallow the file. That is wrong for the languages whose ordinary
// quotes span lines (PHP, Ruby, Rust), and it never sees the forms that have
// a delimiter of their own: heredocs, Rust's r#"..."#, C#'s @"...", Ruby's
// %q{...}. litSyntax says which of them a file's language has.
type litSyntax struct {
	// spansLines: '...' and "..." may hold line breaks. It is honoured only
	// for a string that starts as a statement does (startsAsSQL), so a stray
	// apostrophe still ends with its line.
	spansLines bool
	// heredoc is the operator that opens one, "" for none.
	heredoc string
	// percent: Ruby's %q{...}, %Q(...) and %(...).
	percent bool
	// rust: r"...", r#"..."#, and ' as a lifetime mark.
	rust bool
	// verbatim: C#'s @"...", $@"..." and @$"...", where "" is a quote and a
	// backslash is itself.
	verbatim bool
}

func litSyntaxOf(file string) litSyntax {
	switch strings.ToLower(path.Ext(file)) {
	case ".php":
		return litSyntax{spansLines: true, heredoc: "<<<"}
	case ".rb", ".rake":
		return litSyntax{spansLines: true, heredoc: "<<", percent: true}
	case ".rs":
		return litSyntax{spansLines: true, rust: true}
	case ".cs":
		return litSyntax{verbatim: true}
	case ".sh", ".bash", ".zsh", ".pl", ".pm":
		return litSyntax{spansLines: true, heredoc: "<<"}
	}
	return litSyntax{}
}

// maxLiteralBytes bounds the search for the end of a string that spans
// lines, so an unterminated one costs a bounded scan.
const maxLiteralBytes = 64 << 10

var sqlFirstWords = map[string]bool{
	"select": true, "with": true, "insert": true, "update": true, "delete": true,
	"create": true, "alter": true, "drop": true, "truncate": true, "merge": true,
}

// startsAsSQL reports whether the first word of s, past white space and SQL
// line comments, opens a statement.
func startsAsSQL(s string) bool {
	for {
		s = strings.TrimLeft(s, " \t\r\n")
		if !strings.HasPrefix(s, "--") {
			break
		}
		nl := strings.IndexByte(s, '\n')
		if nl < 0 {
			return false
		}
		s = s[nl+1:]
	}
	n := 0
	for n < len(s) && n < 9 && (s[n]|0x20 >= 'a' && s[n]|0x20 <= 'z') {
		n++
	}
	if n == len(s) || s[n] != ' ' && s[n] != '\t' && s[n] != '\r' && s[n] != '\n' {
		return false
	}
	return sqlFirstWords[strings.ToLower(s[:n])]
}

// special reads the language's own string form opening at i, if one does.
// text is what the string holds and end the offset just past it.
func (x litSyntax) special(src string, i int) (text string, end int, ok bool) {
	c := src[i]
	if i > 0 && isIdentByte(src[i-1]) && c != '%' {
		return "", 0, false
	}
	switch {
	case x.rust && c == 'r':
		j := i + 1
		for j < len(src) && src[j] == '#' {
			j++
		}
		if j >= len(src) || src[j] != '"' {
			return "", 0, false
		}
		closer := `"` + src[i+1:j]
		n := strings.Index(src[j+1:], closer)
		if n < 0 {
			return "", 0, false
		}
		return src[j+1 : j+1+n], j + 1 + n + len(closer), true
	case x.verbatim && (c == '@' || c == '$'):
		rest := src[i:]
		open := 0
		for _, p := range []string{`@"`, `$@"`, `@$"`} {
			if strings.HasPrefix(rest, p) {
				open = i + len(p)
			}
		}
		if open == 0 {
			return "", 0, false
		}
		for j := open; j < len(src); j++ {
			if src[j] != '"' {
				continue
			}
			if j+1 < len(src) && src[j+1] == '"' {
				j++
				continue
			}
			return strings.ReplaceAll(src[open:j], `""`, `"`), j + 1, true
		}
	case x.percent && c == '%':
		j := i + 1
		if j < len(src) && (src[j] == 'q' || src[j] == 'Q') {
			j++
		}
		if j >= len(src) {
			return "", 0, false
		}
		at := strings.IndexByte("({[<|", src[j])
		if at < 0 || !startsAsSQL(src[j+1:min(len(src), j+1+maxLiteralBytes)]) {
			return "", 0, false
		}
		opener, closer := src[j], ")}]>|"[at]
		depth := 1
		for k := j + 1; k < len(src) && k < j+maxLiteralBytes; k++ {
			switch src[k] {
			case '\\':
				k++
			case closer:
				if depth--; depth == 0 {
					return src[j+1 : k], k + 1, true
				}
			case opener:
				depth++
			}
		}
	}
	return "", 0, false
}

// heredocAt reads a heredoc opener at i: the word that ends it, and the
// offset just past the opener.
func (x litSyntax) heredocAt(src string, i int) (word string, end int, ok bool) {
	if x.heredoc == "" || !strings.HasPrefix(src[i:], x.heredoc) {
		return "", 0, false
	}
	j := i + len(x.heredoc)
	bare := true
	if x.heredoc == "<<<" {
		for j < len(src) && (src[j] == ' ' || src[j] == '\t') {
			j++
		}
	} else if j < len(src) && (src[j] == '~' || src[j] == '-') {
		j++
		bare = false
	}
	quote := byte(0)
	if j < len(src) && (src[j] == '\'' || src[j] == '"') {
		quote = src[j]
		j++
		bare = false
	}
	k := j
	for k < len(src) && isIdentByte(src[k]) {
		k++
	}
	if k == j || src[j] >= '0' && src[j] <= '9' {
		return "", 0, false
	}
	word = src[j:k]
	if quote != 0 {
		if k >= len(src) || src[k] != quote {
			return "", 0, false
		}
		k++
	}
	if bare && x.heredoc == "<<" && word != strings.ToUpper(word) {
		// `list <<item` appends; a heredoc's word is written in capitals.
		return "", 0, false
	}
	return word, k, true
}

// heredocBody is the text from the line starting at from down to the line
// that holds only word, and the offset of what follows word there.
func heredocBody(src string, from int, word string) (text string, end int, ok bool) {
	for at := from; at < len(src); {
		nl := strings.IndexByte(src[at:], '\n')
		line := src[at:]
		if nl >= 0 {
			line = src[at : at+nl]
		}
		trimmed := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(trimmed, word) && (len(trimmed) == len(word) || !isIdentByte(trimmed[len(word)])) {
			// PHP lets the statement go on after the word: `SQL;`, `SQL)`.
			return src[from:at], at + len(line) - len(trimmed) + len(word), true
		}
		if nl < 0 {
			break
		}
		at += nl + 1
	}
	return "", 0, false
}

// quotedAcrossLines is the end (the offset of the closing quote) of the
// string opened before start that holds a line break, or -1 when it is not
// one: the language's quotes end with the line, or what follows is no
// statement.
func (x litSyntax) quotedAcrossLines(src string, start int, quote byte) int {
	limit := min(len(src), start+maxLiteralBytes)
	if !x.spansLines || !startsAsSQL(src[start:limit]) {
		return -1
	}
	for j := start; j < limit; j++ {
		switch src[j] {
		case '\\':
			j++
		case quote:
			return j
		}
	}
	return -1
}
