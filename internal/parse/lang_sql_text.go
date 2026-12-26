package parse

import (
	"bytes"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/internal/sqltext"
	"github.com/sutrakam/graphlume/pkg/model"
)

// transactCreate is the head of a statement that creates a routine, a view or
// a trigger, with the name it creates: plain, "quoted" or [bracketed], behind
// a schema or a database.
var transactCreate = relazy.New(`(?im)^[ \t]*(?:CREATE(?:[ \t\r\n]+OR[ \t\r\n]+(?:ALTER|REPLACE))?)[ \t\r\n]+(PROCEDURE|PROC|FUNCTION|VIEW|TRIGGER)[ \t\r\n]+` +
	`((?:(?:\[[^\]\r\n]+\]|"[^"\r\n]+"|[A-Za-z_@#][\w@#$]*)[ \t]*\.[ \t]*)*)(\[[^\]\r\n]+\]|"[^"\r\n]+"|[A-Za-z_@#][\w@#$]*)`)

// transactGo is the line that ends a batch.
var transactGo = relazy.New(`(?im)^[ \t]*GO[ \t]*(?:\d+[ \t]*)?(?:--[^\r\n]*)?\r?$`)

// addTransactSQL adds the routines, views and triggers of a Transact-SQL
// script that the grammar left out. The grammar is of other dialects: it has
// no `[dbo].[GetUser]`, no parameter list without parentheses and no body of
// plain statements, so a script full of procedures defined none of them. Only a
// file the grammar could not read is looked at, and only text that is
// Transact-SQL by its own marks: a bracketed name, a batch separator or a
// procedure whose parameters begin with an @.
//
// A definition runs to the end of its batch, or to the next one in it. The file
// keeps the status the grammar gave it: what else it holds is still unread.
func addTransactSQL(res *Result, src []byte) {
	if res.ErrorNodes == 0 && res.MissingTokens == 0 {
		return
	}
	src = sqltext.BlankPsql(src)
	code := blankSQLText(src, false)
	batches := transactGo.FindAllIndex(code, -1)
	found := transactCreate.FindAllSubmatchIndex(code, -1)
	if !isTransactSQL(code, batches) {
		addStandardSQL(res, src)
		return
	}
	known := map[string]bool{}
	for _, s := range res.Symbols {
		known[strings.ToLower(s.Name)] = true
	}
	for i, m := range found {
		// A quoted name is blanked in code and read from the source.
		name := sqlName(string(src[m[6]:m[7]]))
		if name == "" || known[strings.ToLower(name)] {
			continue
		}
		end := len(code)
		if i+1 < len(found) {
			end = found[i+1][0]
		}
		for _, b := range batches {
			if b[0] > m[1] {
				end = min(end, b[0])
				break
			}
		}
		end = m[1] + len(bytes.TrimRight(code[m[1]:end], " \t\r\n"))
		start := m[0] + len(code[m[0]:m[1]]) - len(bytes.TrimLeft(code[m[0]:m[1]], " \t\r\n"))
		kind := model.KindFunction
		if strings.EqualFold(string(code[m[2]:m[3]]), "VIEW") {
			kind = model.KindClass
		}
		known[strings.ToLower(name)] = true
		res.Symbols = append(res.Symbols, model.Symbol{
			Kind: kind, Name: name, Exported: true, ParamCount: model.ArityUnknown, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
			Range: model.Range{Start: sqlPosition(src, start), End: sqlPosition(src, end)},
		})
	}
}

func isTransactSQL(code []byte, batches [][]int) bool {
	return len(batches) > 0 || bytes.Contains(code, []byte("].[")) || bytes.Contains(bytes.ToUpper(code), []byte("OR ALTER")) || transactParam.Match(code)
}

// transactParam is a procedure whose first parameter follows its name.
var transactParam = relazy.New(`(?i)\bPROC(?:EDURE)?[ \t\r\n]+[^\s(]+[ \t\r\n]*\(?[ \t\r\n]*@`)

func sqlPosition(src []byte, at int) model.Position {
	return model.Position{Line: bytes.Count(src[:at], []byte{'\n'}) + 1, Col: at - lineStart(src, at)}
}

// blankSQLText is a script with its comments and string literals blanked, so a
// statement quoted in one is not read as code. With dollar, so are PostgreSQL's
// $$ and $tag$ strings, which hold the bodies of its functions; elsewhere a
// dollar can be part of a name. Offsets are unchanged.
func blankSQLText(src []byte, dollar bool) []byte {
	out := append([]byte(nil), src...)
	blank := func(from, to int) {
		for i := from; i < to && i < len(out); i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	unclosed := 0
	for i := 0; i < len(src); {
		switch {
		case src[i] == '-' && i+1 < len(src) && src[i+1] == '-':
			end := len(src)
			if j := bytes.IndexByte(src[i:], '\n'); j >= 0 {
				end = i + j
			}
			blank(i, end)
			i = end
		case src[i] == '/' && i+1 < len(src) && src[i+1] == '*':
			end := len(src)
			if j := bytes.Index(src[i+2:], []byte("*/")); j >= 0 {
				end = i + 2 + j + 2
			}
			blank(i, end)
			i = end
		case src[i] == '\'':
			end := i + 1
			for end < len(src) && src[end] != '\'' {
				end++
			}
			blank(i, end+1)
			i = end + 1
		case dollar && src[i] == '$' && unclosed < maxUnclosed && (i == 0 || !isSQLNameByte(src[i-1])):
			tag := dollarTag.Find(src[i:min(len(src), i+maxDollarTag)])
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
			end += i + 2*len(tag)
			blank(i, end)
			i = end
		default:
			i++
		}
	}
	return out
}

const (
	maxDollarTag = 66 // a name of 63 bytes, PostgreSQL's longest, between two dollars
	maxUnclosed  = 64 // each costs a search to the end of the file
)

var dollarTag = relazy.New(`^\$(?:[A-Za-z_]\w*)?\$`)

func isSQLNameByte(b byte) bool {
	return b == '_' || b == '$' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= 0x80
}

// standardCreate is transactCreate for the other dialects, and for indexes too.
var standardCreate = relazy.New("(?im)^[ \\t]*CREATE[ \\t\\r\\n]+(?:OR[ \\t\\r\\n]+REPLACE[ \\t\\r\\n]+)?" +
	"(?:(?:CONSTRAINT|MATERIALIZED|RECURSIVE|TEMP|TEMPORARY|UNIQUE|EDITIONABLE|NONEDITIONABLE|DEFINER[ \\t]*=[ \\t]*[^ \\t\\r\\n]+)[ \\t\\r\\n]+)*" +
	"(PROCEDURE|FUNCTION|VIEW|TRIGGER|INDEX)[ \\t\\r\\n]+(?:CONCURRENTLY[ \\t\\r\\n]+)?(?:IF[ \\t\\r\\n]+NOT[ \\t\\r\\n]+EXISTS[ \\t\\r\\n]+)?" +
	"((?:(?:`[^`\\r\\n]+`|\"[^\"\\r\\n]+\"|[A-Za-z_][\\w$]*)[ \\t]*\\.[ \\t]*)*)(`[^`\\r\\n]+`|\"[^\"\\r\\n]+\"|[A-Za-z_][\\w$]*)")

var (
	sqlBegin     = relazy.New(`(?i)\bBEGIN\b`)
	sqlDelimiter = relazy.New(`(?im)^[ \t]*DELIMITER\b`)
	sqlNext      = relazy.New(`(?im)^[ \t]*(?:CREATE|DELIMITER)\b`)
)

// addStandardSQL adds the routines, views, triggers and indexes that a script
// of another dialect creates and the grammar left out: one expression it cannot
// read, such as an array operator in a CHECK, can cost it every statement up to
// the end of the file. Tables are not among them: internal/analyze/db reads
// those from the text already.
//
// A definition runs to its semicolon, or, when its body is written out between
// BEGIN and END, to the next statement that creates something.
func addStandardSQL(res *Result, src []byte) {
	// MySQL has no such strings, and its scripts use $$ to end a statement.
	code := blankSQLText(src, !sqlDelimiter.Match(src))
	type def struct {
		kind string
		name string
		line int // a function can be overloaded
	}
	known := map[def]bool{}
	for _, s := range res.Symbols {
		known[def{string(s.Kind), strings.ToLower(s.Name), s.Range.Start.Line}] = true
	}
	found := standardCreate.FindAllSubmatchIndex(code, -1)
	line, counted := 1, 0
	position := func(at int) model.Position { // at never goes back before a definition's start
		return model.Position{Line: line + bytes.Count(src[counted:at], []byte{'\n'}), Col: at - lineStart(src, at)}
	}
	for i, m := range found {
		name := sqlName(string(src[m[6]:m[7]]))
		if name == "" || strings.EqualFold(name, "ON") { // an index may have no name
			continue
		}
		kind := model.KindFunction
		switch strings.ToUpper(string(code[m[2]:m[3]])) {
		case "VIEW":
			kind = model.KindClass
		case "INDEX":
			kind = model.KindVariable
		}
		start := m[0] + len(code[m[0]:m[1]]) - len(bytes.TrimLeft(code[m[0]:m[1]], " \t\r\n"))
		from := position(start)
		line, counted = from.Line, start
		read := false
		for l := from.Line; l <= position(m[6]).Line && !read; l++ {
			read = known[def{string(kind), strings.ToLower(name), l}]
		}
		if read {
			continue
		}
		limit := len(code)
		if i+1 < len(found) {
			limit = found[i+1][0]
		}
		end := limit
		if i := bytes.IndexByte(code[m[1]:limit], ';'); i >= 0 {
			end = m[1] + i + 1
		}
		if kind == model.KindFunction && sqlBegin.Match(code[m[1]:end]) {
			end = limit
			if next := sqlNext.FindIndex(code[m[1]:limit]); next != nil {
				end = m[1] + next[0]
			}
		}
		end = m[1] + len(bytes.TrimRight(code[m[1]:end], " \t\r\n"))
		res.Symbols = append(res.Symbols, model.Symbol{
			Kind: kind, Name: name, Exported: true, ParamCount: model.ArityUnknown, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
			Range: model.Range{Start: from, End: position(end)},
		})
	}
}
