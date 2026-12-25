package parse

import (
	"bytes"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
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
	code := blankSQLText(src)
	batches := transactGo.FindAllIndex(code, -1)
	found := transactCreate.FindAllSubmatchIndex(code, -1)
	if len(found) == 0 || !isTransactSQL(code, batches) {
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
// statement quoted in one is not read as code. Offsets are unchanged.
func blankSQLText(src []byte) []byte {
	out := append([]byte(nil), src...)
	blank := func(from, to int) {
		for i := from; i < to && i < len(out); i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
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
		default:
			i++
		}
	}
	return out
}
