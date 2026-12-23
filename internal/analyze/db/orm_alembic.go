package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Alembic migrations. `op.create_table("item", ...)` declares a table, and
// the other operations work on one declared elsewhere. The table is the first
// argument of some operations and the second of those that name a constraint
// or an index first. A repository whose models state no `__tablename__`
// (SQLModel) declares its tables here and nowhere else.

var (
	alembicImport = relazy.New(`(?m)^\s*(?:from\s+alembic\b|import\s+alembic\b)`)
	alembicOp     = relazy.New(`\bop\s*\.\s*(\w+)\s*\(`)
	alembicStr    = relazy.New(`^\s*[rbuRBU]?["']([\w.]+)["']\s*$`)
	alembicColumn = relazy.New(`\bColumn\(\s*["'](\w+)["']`)
	alembicKwarg  = relazy.New(`\btable_name\s*=\s*["']([\w.]+)["']`)
)

// alembicTableArg says which positional argument of an operation names the
// table it works on.
var alembicTableArg = map[string]int{
	"create_table": 0, "drop_table": 0, "add_column": 0, "drop_column": 0, "alter_column": 0,
	"rename_table": 0, "batch_alter_table": 0, "bulk_insert": -1, "create_table_comment": 0,
	"drop_table_comment": 0,
	"create_index":       1, "drop_index": 1, "create_unique_constraint": 1, "drop_constraint": 1,
	"create_primary_key": 1, "create_check_constraint": 1, "create_foreign_key": 1,
	"create_exclude_constraint": 1,
}

func alembicStatements(src string) []ORMStatement {
	if !alembicImport.MatchString(src) {
		return nil
	}
	var out []ORMStatement
	for _, ix := range alembicOp.FindAllStringSubmatchIndex(src, -1) {
		op := src[ix[2]:ix[3]]
		pos, known := alembicTableArg[op]
		if !known || pos < 0 {
			continue
		}
		lineStart := strings.LastIndexByte(src[:ix[0]], '\n') + 1
		if ormCommentLine(strings.TrimSpace(src[lineStart:ix[0]])) {
			continue
		}
		body := pyCallBody(src, ix[1])
		args := pyTopLevelArgs(body)
		table := ""
		if pos < len(args) {
			if m := alembicStr.FindStringSubmatch(args[pos]); m != nil {
				table = m[1]
			}
		}
		if table == "" {
			if m := alembicKwarg.FindStringSubmatch(body); m != nil {
				table = m[1]
			}
		}
		if table == "" {
			continue
		}
		if k := strings.LastIndexByte(table, '.'); k >= 0 {
			table = table[k+1:]
		}
		line := 1 + strings.Count(src[:ix[0]], "\n")
		st, ok := emit("alembic", "alembic."+op, AccessDDL, line, true, table)
		if !ok {
			continue
		}
		st.Existing = op != "create_table"
		if op == "create_table" {
			for _, c := range alembicColumn.FindAllStringSubmatch(body, -1) {
				st.Columns = append(st.Columns, strings.ToLower(c[1]))
			}
		}
		out = append(out, st)
	}
	return out
}

// pyCallBody returns the text between the parenthesis that opens at open-1
// and its match, strings respected. An unclosed call yields what follows.
func pyCallBody(src string, open int) string {
	depth, i := 1, open
	for ; i < len(src) && depth > 0; i++ {
		switch c := src[i]; c {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case '"', '\'':
			for i++; i < len(src) && src[i] != c && src[i] != '\n'; i++ {
				if src[i] == '\\' {
					i++
				}
			}
		case '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		}
	}
	if depth == 0 {
		return src[open : i-1]
	}
	return src[open:]
}

// pyTopLevelArgs splits a call's argument text on its top-level commas.
func pyTopLevelArgs(body string) []string {
	var args []string
	depth, start := 0, 0
	for i := 0; i < len(body); i++ {
		switch c := body[i]; c {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case '"', '\'':
			for i++; i < len(body) && body[i] != c && body[i] != '\n'; i++ {
				if body[i] == '\\' {
					i++
				}
			}
		case ',':
			if depth == 0 {
				args = append(args, body[start:i])
				start = i + 1
			}
		}
	}
	if strings.TrimSpace(body[start:]) != "" {
		args = append(args, body[start:])
	}
	return args
}
