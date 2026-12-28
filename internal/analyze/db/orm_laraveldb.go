package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Laravel's query builder. `DB::table('users')->where(...)->update(...)`
// names its table as a literal, so there is no model and nothing to resolve;
// a table held in a variable is not reported.

var (
	laravelTable = relazy.New(`(\\?(?:\w+\\)*DB)::(?:connection\([^)]*\)\s*->\s*)?table\s*\(\s*['"](?:\w+\.)?(\w+)(?:\s+as\s+\w+)?['"]\s*(?:,\s*['"]\w+['"]\s*)?\)`)
	phpDBImport  = relazy.New(`(?m)^\s*use\s+([\w\\]+\\)?DB\s*;`)
	phpNamespace = relazy.New(`(?m)^\s*(?:<\?php\s+)?namespace\s+[\w\\]+\s*[;{]`)
)

var laravelTableMethods = ormMethods{
	read: methodSet("get", "first", "find", "value", "pluck", "count", "exists", "doesntExist", "sum", "max", "min", "avg",
		"paginate", "simplePaginate", "cursorPaginate", "cursor", "chunk", "chunkById", "each", "lazy", "select", "where",
		"whereIn", "orderBy", "join", "leftJoin", "rightJoin", "crossJoin", "sole", "toSql"),
	write: methodSet("insert", "insertGetId", "insertOrIgnore", "insertUsing", "update", "upsert", "delete", "truncate",
		"increment", "decrement"),
	both: methodSet("updateOrInsert"),
}

// laravelDB reports whether DB in this file is Laravel's facade: imported as
// such, or, in a file with neither a namespace nor another DB, the alias
// Laravel registers for it.
func laravelDB(src string) bool {
	if m := phpDBImport.FindStringSubmatch(src); m != nil {
		return m[1] == "" || strings.EqualFold(strings.TrimPrefix(m[1], `\`), `Illuminate\Support\Facades\`)
	}
	return !phpNamespace.MatchString(src) && !strings.Contains(src, "class DB")
}

func laravelTableStatements(src string) []ORMStatement {
	builder := strings.Contains(src, "DB::")
	if !builder && !strings.Contains(src, `Illuminate\`) {
		return nil
	}
	facade := builder && laravelDB(src)
	lines := strings.Split(src, "\n")
	var out []ORMStatement
	used := false
	for i, l := range lines {
		if !builder || ormCommentLine(strings.TrimSpace(l)) {
			continue
		}
		for _, ix := range laravelTable.FindAllStringSubmatchIndex(l, -1) {
			name := l[ix[2]:ix[3]]
			// \DB is the registered alias; a qualified one says which it is.
			if name == "DB" && !facade || name != "DB" && name != `\DB` &&
				!strings.EqualFold(strings.TrimPrefix(name, `\`), `Illuminate\Support\Facades\DB`) {
				continue
			}
			used = true
			chain, _, open := strings.Cut(l[ix[1]:], ";")
			for j := i + 1; !open && j < len(lines) && j <= i+15; j++ {
				n := strings.TrimSpace(lines[j])
				if !strings.HasPrefix(n, "->") && !strings.HasPrefix(n, "}") && !ormCommentLine(n) {
					continue // an argument that goes over lines
				}
				n, _, open = strings.Cut(n, ";")
				chain += " " + n
			}
			method, access := ormClassify(chain, laravelTableMethods)
			if access == "" {
				continue
			}
			if st, ok := emit("eloquent", "eloquent.DB::table."+method, access, i+1, true, l[ix[4]:ix[5]]); ok {
				out = append(out, st)
			}
		}
	}
	// A join on a builder or a model's query. A collection's join takes two
	// separators, and no column.
	if !used && !strings.Contains(src, `Illuminate\`) {
		return out
	}
	for i, l := range lines {
		if ormCommentLine(strings.TrimSpace(l)) {
			continue
		}
		for _, m := range phpJoin.FindAllStringSubmatch(l, -1) {
			verb, table := m[1], m[2]
			if verb == "" {
				verb, table = m[3], m[4]
			}
			if st, ok := emit("eloquent", "eloquent."+verb, AccessRead, i+1, true, table); ok {
				out = append(out, st)
			}
		}
	}
	return out
}
