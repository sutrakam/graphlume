package parse

import (
	"bytes"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Two ways a file is adjusted before its first parse, for text the grammar
// cannot read at all.
//
// A normalizer (sourceNormalizers, mask_fsharp.go) overwrites a construct and
// keeps the length. Where it overwrites something a reader should still see, a
// keyword of a signature or a digit of a name, the language is listed in
// readsWritten: the tree comes from the overwritten text, and every name,
// signature and hash from the text as written, which the equal lengths make
// the same bytes.
//
// A line rewriter changes the length of lines and never their number. It is
// for a source format the grammar does not know, where characters have to be
// added: fixed-form Fortran's continuation mark, and the seven columns
// free-format COBOL lacks. Lines need no correction afterwards; where columns
// moved, the rewriter returns the map back to the written ones.

// readsWritten lists the languages whose normalizer overwrites text that
// names, signatures and hashes are read from.
var readsWritten = map[string]bool{}

// registerReadable sets a normalizer that overwrites such text.
func registerReadable(language string, readable func([]byte) []byte) {
	sourceNormalizers[language] = readable
	readsWritten[language] = true
}

// restoreWritten gives each tag the name its range holds in the file as
// written.
func restoreWritten(language string, written []byte, tags []ts.Tag) {
	for i := range tags {
		if r := tags[i].NameRange; r.StartByte < r.EndByte && int(r.EndByte) <= len(written) {
			tags[i].Name = cleanName(language, string(written[r.StartByte:r.EndByte]))
		}
	}
}

// columnMap turns a position of rewritten text into the written one's column.
type columnMap func(line, col int) int

// lineRewriters holds each language's rewriter. ok is false for a file that
// is read as it is, which is nearly every file; columns is nil when no column
// moved.
var lineRewriters = map[string]func(path string, src []byte) (out []byte, columns columnMap, ok bool){}

// rewriteLines runs the language's rewriter over src as the parse will read
// it, with its lone carriage returns made line feeds. A file over the size limit
// is not parsed, so it is not rewritten either. A byte order mark is no column of
// the source format: the rewriter does not see it, and it is put back after.
func rewriteLines(language, path string, src []byte, limit int) ([]byte, columnMap, bool) {
	rewrite := lineRewriters[language]
	if rewrite == nil || len(src) == 0 || len(src) > limit {
		return nil, nil, false
	}
	text, marked := bytes.CutPrefix(src, utf8Mark)
	out, columns, ok := rewrite(path, normalizeLoneCR(text))
	if !ok || !marked {
		return out, columns, ok
	}
	out = append(bytes.Clone(utf8Mark), out...)
	if columns == nil {
		return out, nil, true
	}
	return out, func(line, col int) int {
		if line != 1 {
			return columns(line, col)
		}
		return columns(line, max(col-len(utf8Mark), 0)) + len(utf8Mark)
	}, true
}

// moveColumns replaces the columns of a result read from rewritten text.
func moveColumns(res *Result, columns columnMap) {
	if res == nil || columns == nil {
		return
	}
	move := func(p *model.Position) {
		if p.Line > 0 {
			p.Col = columns(p.Line, p.Col)
		}
	}
	for i := range res.Symbols {
		move(&res.Symbols[i].Range.Start)
		move(&res.Symbols[i].Range.End)
	}
	for i := range res.Imports {
		move(&res.Imports[i].Range.Start)
		move(&res.Imports[i].Range.End)
	}
	for i := range res.References {
		move(&res.References[i].Range.Start)
		move(&res.References[i].Range.End)
		move(&res.References[i].Value)
	}
}

// blankKeepingLines overwrites text with spaces, line feeds and carriage
// returns kept.
func blankKeepingLines(text []byte) {
	for i, c := range text {
		if c != '\n' && c != '\r' {
			text[i] = ' '
		}
	}
}

// cLikeCode calls code for each identifier of src that is in neither a comment
// (`//`, `/* */`, and `#` to the end of the line where hash is set) nor a
// string. A quote with no closing one on its line ends there.
func cLikeCode(src []byte, hash bool, code func(start, end int)) {
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '/' && i+1 < len(src) && src[i+1] == '/', c == '#' && hash:
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			end := bytes.Index(src[i+2:], []byte("*/"))
			if end < 0 {
				return
			}
			i += end + 4
		case c == '"' || c == '\'':
			i = skipQuoted(src, i)
		case isIdentStart(c):
			start := i
			for i < len(src) && isIdentByte(src[i]) {
				i++
			}
			code(start, i)
		case c >= '0' && c <= '9':
			for i < len(src) && isIdentByte(src[i]) {
				i++
			}
		default:
			i++
		}
	}
}

// nextWord is the identifier after offset i, past spaces, tabs and line
// breaks, and "" when something else stands there.
func nextWord(src []byte, i int) string {
	for i < len(src) && (src[i] == ' ' || src[i] == '\t' || src[i] == '\n' || src[i] == '\r') {
		i++
	}
	start := i
	for i < len(src) && isIdentByte(src[i]) {
		i++
	}
	return string(src[start:i])
}
