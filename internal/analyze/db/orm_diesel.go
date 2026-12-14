package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Diesel. `table! { users (id) { ... } }` (or `diesel::table!`) declares a
// table and the module that names it; `#[sql_name = "x"]` above the name
// overrides the SQL name, so a declaration is always certain. A query names
// the module: `diesel::insert_into(users::table)`, `users::table.filter(..)`.
// A module the same file does not declare is reported by its own name, which
// is Diesel's default SQL name, and is not certain.

var (
	dieselOpen    = relazy.New(`^(?:diesel::)?table!\s*\{`)
	dieselName    = relazy.New(`^(?:\w+\.)?(\w+)\s*(?:\([^)]*\)\s*)?\{`)
	dieselSQLName = relazy.New(`^#\[sql_name\s*=\s*"([^"]+)"\]`)
	dieselWrite   = relazy.New(`\b(insert_into|replace_into|update|delete)\s*\(\s*(\w+)::table\b`)
	dieselRead    = relazy.New(`\b(\w+)::table\s*\.\s*(filter|select|find|load|first|count|order|order_by|limit|inner_join|left_join|left_outer_join|get_result|get_results)\b`)
)

func dieselStatements(src string) []ORMStatement {
	if !ormGated(src, "use diesel", "extern crate diesel", "diesel::") {
		return nil
	}
	lines := strings.Split(src, "\n")
	tables := map[string]string{}
	var out []ORMStatement
	for i := 0; i < len(lines); i++ {
		if !dieselOpen.MatchString(strings.TrimSpace(lines[i])) {
			continue
		}
		depth, sqlName := 1, ""
		for j := i + 1; j < len(lines) && depth > 0; j++ {
			t := strings.TrimSpace(lines[j])
			if depth == 1 {
				if m := dieselSQLName.FindStringSubmatch(t); m != nil {
					sqlName = m[1]
				} else if m := dieselName.FindStringSubmatch(t); m != nil {
					name := m[1]
					if sqlName == "" {
						sqlName = name
					}
					tables[name] = sqlName
					if st, ok := emit("diesel", "diesel.table", AccessDDL, j+1, true, sqlName); ok {
						out = append(out, st)
					}
					sqlName = ""
				}
			}
			depth += strings.Count(t, "{") - strings.Count(t, "}")
			i = j
		}
	}
	resolve := func(mod string) (string, bool) {
		if t, ok := tables[mod]; ok {
			return t, true
		}
		return mod, false
	}
	for i, l := range lines {
		if ormCommentLine(strings.TrimSpace(l)) {
			continue
		}
		written := map[string]bool{}
		for _, m := range dieselWrite.FindAllStringSubmatch(l, -1) {
			table, certain := resolve(m[2])
			written[m[2]] = true
			if st, ok := emit("diesel", "diesel."+m[1], AccessWrite, i+1, certain, table); ok {
				out = append(out, st)
			}
		}
		for _, m := range dieselRead.FindAllStringSubmatch(l, -1) {
			if written[m[1]] {
				continue // the filter of an update or a delete, not a separate read
			}
			table, certain := resolve(m[1])
			if st, ok := emit("diesel", "diesel."+m[2], AccessRead, i+1, certain, table); ok {
				out = append(out, st)
			}
		}
	}
	return out
}
