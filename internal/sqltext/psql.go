// Package sqltext reads what a SQL script holds besides SQL: the psql client's own lines.
package sqltext

import "bytes"

const (
	maxDollarTag = 66 // a name of 63 bytes, PostgreSQL's longest, between two dollars
	maxUnclosed  = 64 // each costs a search to the end of the file
)

// BlankPsql returns a script with the lines that are psql's and not SQL
// overwritten by spaces, and src itself when there are none:
//
//   - a meta-command, from its backslash to the end of the line: `\echo done`,
//     `\set x 1`, `\if :x`. No semicolon ends one, so it was read as the start
//     of the statement after it, and that statement was lost. One that sends
//     the statement before it (`SELECT 1 \gexec`) becomes a semicolon;
//   - the rows that follow `COPY t FROM stdin;`, up to the line `\.`, which
//     are data (pg_dump writes a whole table that way).
//
// A backslash inside a string, a quoted name, a comment or a dollar-quoted
// body is left alone. Offsets and line breaks are unchanged.
func BlankPsql(src []byte) []byte {
	if bytes.IndexByte(src, '\\') < 0 {
		return src
	}
	out := src
	blank := func(from, to int) {
		if &out[0] == &src[0] {
			out = append([]byte(nil), src...)
		}
		for i := from; i < to; i++ {
			if out[i] != '\n' && out[i] != '\r' {
				out[i] = ' '
			}
		}
	}
	lineEnd := func(i int) int {
		if j := bytes.IndexByte(src[i:], '\n'); j >= 0 {
			return i + j
		}
		return len(src)
	}
	skipTo := func(from int, end []byte) int {
		if j := bytes.Index(src[from:], end); j >= 0 {
			return from + j + len(end)
		}
		return len(src)
	}
	unclosed := 0
	statement := -1 // where the statement being read starts
	lastRow := bytes.LastIndex(src, []byte("\n\\."))
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '-' && i+1 < len(src) && src[i+1] == '-':
			i = lineEnd(i)
			continue
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			i = skipTo(i+2, []byte("*/"))
			continue
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
			continue
		case c == '\\' && metaCommand(src[i+1:]):
			end := lineEnd(i)
			blank(i, end)
			if sendsStatement(src[i+1 : end]) {
				out[i] = ';'
				statement = -1
			}
			i = end
			continue
		}
		if statement < 0 {
			statement = i
		}
		switch {
		case c == '\'' || c == '"':
			i = skipTo(i+1, []byte{c})
		case c == '$' && unclosed < maxUnclosed && (i == 0 || !isNameByte(src[i-1])):
			tag := dollarTag(src[i:min(len(src), i+maxDollarTag)])
			if tag == nil {
				i++
				continue
			}
			end := bytes.Index(src[i+len(tag):], tag)
			if end < 0 {
				unclosed++
				i += len(tag)
				continue
			}
			i += end + 2*len(tag)
		case c == ';':
			i++
			if i <= lastRow && copiesFromInput(src[statement:i-1]) {
				from := lineEnd(i)
				if j := bytes.Index(src[from:], []byte("\n\\.")); j >= 0 {
					end := lineEnd(from + j + 1)
					blank(from, end)
					i = end
				}
			}
			statement = -1
		default:
			i++
		}
	}
	return out
}

// metaCommand reports whether the text after a backslash is a psql command: a
// word, or one of its one-character commands.
func metaCommand(rest []byte) bool {
	return len(rest) > 0 && (isLetter(rest[0]) || rest[0] == '!' || rest[0] == '?' || rest[0] == '.')
}

// sendsStatement reports whether a command sends the statement written before
// it, as a semicolon does.
func sendsStatement(command []byte) bool {
	n := 0
	for n < len(command) && isLetter(command[n]) {
		n++
	}
	switch string(command[:n]) {
	case "g", "gx", "gexec", "gset", "gdesc", "crosstabview", "watch", "G":
		return true
	}
	return false
}

// copiesFromInput reports whether a statement is a COPY whose rows follow it.
func copiesFromInput(statement []byte) bool {
	if len(statement) < 4 || !bytes.EqualFold(statement[:4], []byte("COPY")) {
		return false
	}
	words := bytes.Fields(statement)
	for i := 1; i < len(words); i++ {
		if bytes.EqualFold(words[i], []byte("STDIN")) && bytes.EqualFold(words[i-1], []byte("FROM")) {
			return true
		}
	}
	return false
}

// dollarTag is the `$$` or `$name$` that text begins with, or nil.
func dollarTag(text []byte) []byte {
	for i := 1; i < len(text); i++ {
		if text[i] == '$' {
			return text[:i+1]
		}
		if !isNameByte(text[i]) || i == 1 && text[i] >= '0' && text[i] <= '9' {
			return nil
		}
	}
	return nil
}

func isLetter(b byte) bool { return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }

func isNameByte(b byte) bool {
	return b == '_' || b == '$' || b >= '0' && b <= '9' || isLetter(b) || b >= 0x80
}
