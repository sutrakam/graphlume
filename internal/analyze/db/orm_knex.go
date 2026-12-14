package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Knex. A query builder, not an ORM: there are no models, and the table is the
// string literal a chain starts from — `knex('users')`, `.from('users')`,
// `.into('users')`. A table spelled by a variable is not reported. Schema
// builder calls are DDL: createTable declares the table, alterTable, table and
// dropTable work on one declared elsewhere.

var (
	knexImport   = relazy.New(`(?:require\s*\(\s*|from\s+)['"]knex['"]`)
	knexInstance = relazy.New(`\b(?:const|let|var)\s+(\w+)\s*=\s*(?:require\s*\(\s*['"]knex['"]\s*\)|knex|Knex)\s*\(`)
	knexSchema   = relazy.New(`\.schema\s*\.\s*(createTable|createTableIfNotExists|alterTable|table|dropTable|dropTableIfExists|renameTable)\s*\(\s*['"](?:\w+\.)?(\w+)['"]`)
	knexCall     = relazy.New(`([A-Za-z_$][\w$]*)\s*\(\s*['"](?:\w+\.)?(\w+)(?:\s+as\s+\w+)?['"]\s*\)`)
	knexFromInto = relazy.New(`\.\s*(from|into)\s*\(\s*['"](?:\w+\.)?(\w+)(?:\s+as\s+\w+)?['"]\s*\)`)
)

var knexMethods = ormMethods{
	read: methodSet("where", "orWhere", "whereIn", "whereNot", "first", "select", "pluck", "count", "join",
		"leftJoin", "orderBy", "limit", "offset", "sum", "max", "min", "avg", "groupBy"),
	write: methodSet("insert", "update", "del", "delete", "truncate", "increment", "decrement", "upsert"),
}

func knexStatements(src string) []ORMStatement {
	if !knexImport.MatchString(src) {
		return nil
	}
	recv := map[string]bool{"knex": true}
	for _, m := range knexInstance.FindAllStringSubmatch(src, -1) {
		recv[m[1]] = true
	}
	lines := strings.Split(src, "\n")
	var out []ORMStatement
	for i, l := range lines {
		if ormCommentLine(strings.TrimSpace(l)) {
			continue
		}
		for _, m := range knexSchema.FindAllStringSubmatch(l, -1) {
			if st, ok := emit("knex", "knex."+m[1], AccessDDL, i+1, true, m[2]); ok {
				st.Existing = !strings.HasPrefix(m[1], "createTable")
				out = append(out, st)
			}
		}
		for _, ix := range knexCall.FindAllStringSubmatchIndex(l, -1) {
			if ix[0] > 0 && (l[ix[0]-1] == '.' || isWordByte(l[ix[0]-1])) {
				continue // a method of something else, not the knex instance
			}
			if !recv[l[ix[2]:ix[3]]] {
				continue
			}
			chain := l[ix[1]:]
			for j := i + 1; j < len(lines) && j <= i+3; j++ {
				n := strings.TrimSpace(lines[j])
				if !strings.HasPrefix(n, ".") {
					break
				}
				chain += " " + n
			}
			method, access := ormClassify(chain, knexMethods)
			if access == "" {
				continue
			}
			if st, ok := emit("knex", "knex."+method, access, i+1, true, l[ix[4]:ix[5]]); ok {
				out = append(out, st)
			}
		}
		for _, m := range knexFromInto.FindAllStringSubmatch(l, -1) {
			access := AccessRead
			if m[1] == "into" {
				access = AccessWrite
			}
			if st, ok := emit("knex", "knex."+m[1], access, i+1, true, m[2]); ok {
				out = append(out, st)
			}
		}
	}
	return out
}
