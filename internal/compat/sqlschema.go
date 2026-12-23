package compat

import (
	"fmt"
	"regexp"
	"strings"
)

type sqlColumn struct {
	typ     string
	notNull bool
	hasDef  bool
	path    string
	line    int
}

type sqlTable struct {
	cols map[string]*sqlColumn
	path string
	line int
}

type sqlSchema map[string]*sqlTable

var (
	sqlCreateRe  = regexp.MustCompile(`(?is)^create\s+(?:temporary\s+|temp\s+)?table\s+(?:if\s+not\s+exists\s+)?([^\s(]+)\s*\((.*)\)[^)]*$`)
	sqlDropTblRe = regexp.MustCompile(`(?is)^drop\s+table\s+(?:if\s+exists\s+)?([^\s,;]+)`)
	sqlAlterRe   = regexp.MustCompile(`(?is)^alter\s+table\s+(?:only\s+)?(?:if\s+exists\s+)?([^\s]+)\s+(.*)$`)
	sqlAddRe     = regexp.MustCompile(`(?is)^add\s+(?:column\s+)?(?:if\s+not\s+exists\s+)?(.+)$`)
	sqlDropColRe = regexp.MustCompile(`(?is)^drop\s+(?:column\s+)?(?:if\s+exists\s+)?([^\s,]+)`)
	sqlTypeRe    = regexp.MustCompile(`(?is)^(?:alter\s+(?:column\s+)?|modify\s+(?:column\s+)?)([^\s]+)\s+(?:set\s+data\s+)?(?:type\s+)?(.+)$`)
	sqlRenameRe  = regexp.MustCompile(`(?is)^rename\s+column\s+([^\s]+)\s+to\s+([^\s,]+)`)
)

func sqlIdent(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "."); i >= 0 && !strings.ContainsAny(s[i+1:], "\"`[") {
		s = s[i+1:]
	}
	return strings.ToLower(strings.Trim(s, "\"`[]'"))
}

var constraintWords = []string{"primary", "foreign", "unique", "constraint", "check", "key", "index", "exclude", "like", "fulltext"}

func parseColumn(def, path string, line int) (string, *sqlColumn, bool) {
	def = strings.TrimSpace(def)
	f := strings.Fields(def)
	if len(f) < 2 {
		return "", nil, false
	}
	first := strings.ToLower(f[0])
	for _, w := range constraintWords {
		if first == w {
			return "", nil, false
		}
	}
	up := strings.ToUpper(def)
	typ := strings.ToLower(f[1])
	return sqlIdent(f[0]), &sqlColumn{
		typ:     typ,
		notNull: strings.Contains(up, "NOT NULL") || strings.Contains(up, "PRIMARY KEY"),
		hasDef:  strings.Contains(up, "DEFAULT") || strings.Contains(up, "AUTO_INCREMENT") || strings.Contains(up, "SERIAL"),
		path:    path,
		line:    line,
	}, true
}

// splitTop splits on commas outside parentheses.
func splitTop(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

// buildSchema applies every .sql file's statements in path order, the order
// migration tools apply them, and returns the resulting schema.
func buildSchema(files map[string]string) sqlSchema {
	sc := sqlSchema{}
	for _, path := range unionKeys(files, nil, ".sql") {
		text := blankComments(files[path], "--")
		text = blankComments(text, "#")
		line := 1
		for _, raw := range splitStatements(text) {
			lead := len(raw) - len(strings.TrimLeft(raw, " \t\r\n"))
			stmtLine := line + strings.Count(raw[:lead], "\n")
			line += strings.Count(raw, "\n") + 0
			applySQL(sc, strings.TrimSpace(raw), path, stmtLine)
		}
	}
	return sc
}

func splitStatements(text string) []string {
	var out []string
	start, quote := 0, byte(0)
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"' || c == '`':
			quote = c
		case c == ';':
			out = append(out, text[start:i])
			start = i + 1
		}
	}
	return append(out, text[start:])
}

func applySQL(sc sqlSchema, stmt, path string, line int) {
	if stmt == "" {
		return
	}
	if m := sqlCreateRe.FindStringSubmatch(stmt); m != nil {
		t := &sqlTable{cols: map[string]*sqlColumn{}, path: path, line: line}
		for i, def := range splitTop(m[2]) {
			if name, col, ok := parseColumn(def, path, line+strings.Count(m[2][:offsetOf(m[2], i)], "\n")); ok {
				t.cols[name] = col
			}
		}
		sc[sqlIdent(m[1])] = t
		return
	}
	if m := sqlDropTblRe.FindStringSubmatch(stmt); m != nil {
		delete(sc, sqlIdent(m[1]))
		return
	}
	m := sqlAlterRe.FindStringSubmatch(stmt)
	if m == nil {
		return
	}
	t := sc[sqlIdent(m[1])]
	if t == nil {
		return
	}
	for _, clause := range splitTop(m[2]) {
		clause = strings.TrimSpace(clause)
		switch {
		case sqlRenameRe.MatchString(clause):
			r := sqlRenameRe.FindStringSubmatch(clause)
			if c := t.cols[sqlIdent(r[1])]; c != nil {
				delete(t.cols, sqlIdent(r[1]))
				t.cols[sqlIdent(r[2])] = c
			}
		case sqlDropColRe.MatchString(clause) && !strings.HasPrefix(strings.ToLower(clause), "drop constraint") &&
			!strings.HasPrefix(strings.ToLower(clause), "drop index") && !strings.HasPrefix(strings.ToLower(clause), "drop primary"):
			delete(t.cols, sqlIdent(sqlDropColRe.FindStringSubmatch(clause)[1]))
		case sqlAddRe.MatchString(clause):
			if name, col, ok := parseColumn(sqlAddRe.FindStringSubmatch(clause)[1], path, line); ok {
				t.cols[name] = col
			}
		case sqlTypeRe.MatchString(clause):
			r := sqlTypeRe.FindStringSubmatch(clause)
			if c := t.cols[sqlIdent(r[1])]; c != nil {
				cp := *c
				cp.typ = strings.ToLower(strings.Fields(r[2])[0])
				cp.path, cp.line = path, line
				t.cols[sqlIdent(r[1])] = &cp
			}
		}
	}
}

// offsetOf is the byte offset where the i-th top-level comma-separated item of s starts.
func offsetOf(s string, i int) int {
	depth, n := 0, 0
	for j := 0; j < len(s) && n < i; j++ {
		switch s[j] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				n++
				if n == i {
					return j
				}
			}
		}
	}
	return 0
}

func sqlChanges(base, head map[string]string, idx *readers) []Change {
	b, h := buildSchema(base), buildSchema(head)
	var out []Change
	add := func(v Verdict, subj, msg, path string, line int, fqn string) {
		c := Change{Rule: RuleSQL, Verdict: v, Subject: subj, Message: msg, Path: path, Line: line}
		if fqn != "" {
			c.Readers, c.ReadersCapped = idx.of(fqn)
		}
		out = append(out, c)
	}
	for _, name := range sortedKeys(b) {
		bt := b[name]
		ht, ok := h[name]
		if !ok {
			add(Breaking, "table "+name, "table dropped: every query against it fails", bt.path, bt.line, "table:"+name)
			continue
		}
		for _, cn := range sortedKeys(bt.cols) {
			bc := bt.cols[cn]
			subj := fmt.Sprintf("table %s column %s", name, cn)
			fqn := "table:" + name + "." + cn
			hc, ok := ht.cols[cn]
			switch {
			case !ok:
				c := Change{Rule: RuleSQL, Subject: subj, Path: ht.path, Line: ht.line}
				c.Readers, c.ReadersCapped = idx.of(fqn)
				if len(c.Readers) > 0 {
					c.Verdict, c.Message = Breaking, "column dropped while code still reads or writes it"
				} else {
					c.Verdict, c.Message = Risky, "column dropped; no reader in this repository was found, but other services may read it"
				}
				out = append(out, c)
			case hc.typ != bc.typ:
				add(Risky, subj, fmt.Sprintf("type changed from %s to %s: values may be rejected or truncated", bc.typ, hc.typ), hc.path, hc.line, fqn)
			case !bc.notNull && hc.notNull:
				add(Risky, subj, "column became NOT NULL: writers that omit it now fail", hc.path, hc.line, fqn)
			}
		}
		for _, cn := range sortedKeys(ht.cols) {
			if _, existed := bt.cols[cn]; existed {
				continue
			}
			hc := ht.cols[cn]
			subj := fmt.Sprintf("table %s column %s", name, cn)
			if hc.notNull && !hc.hasDef {
				add(Risky, subj, "NOT NULL column added without a default: existing writers that omit it fail", hc.path, hc.line, "")
			} else {
				add(Safe, subj, "column added", hc.path, hc.line, "")
			}
		}
	}
	for _, name := range sortedKeys(h) {
		if _, ok := b[name]; !ok {
			add(Safe, "table "+name, "table added", h[name].path, h[name].line, "")
		}
	}
	return out
}
