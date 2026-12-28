package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Drizzle. The table is the first argument of pgTable / mysqlTable /
// sqliteTable, so a declaration is always certain. A query names the table
// variable as the argument of from / insert / update / delete, or of a join.

var (
	drizzleTable = relazy.New(`(\w+)\s*=\s*(pgTable|mysqlTable|sqliteTable|singlestoreTable)\(\s*["']([^"']+)["']`)
	drizzleCall  = relazy.New(`\.(from|insert|update|delete)\(\s*(\w+)\s*\)`)
)

func drizzleStatements(src string) []ORMStatement {
	if !strings.Contains(src, "drizzle-orm") {
		return nil
	}
	lines := strings.Split(src, "\n")
	tables := map[string]string{}
	var out []ORMStatement
	for i, l := range lines {
		if m := drizzleTable.FindStringSubmatch(l); m != nil {
			tables[m[1]] = m[3]
			if st, ok := emit("drizzle", "drizzle."+m[2], AccessDDL, i+1, true, m[3]); ok {
				out = append(out, st)
			}
		}
	}
	for i, l := range lines {
		if ormCommentLine(strings.TrimSpace(l)) {
			continue
		}
		for _, m := range drizzleCall.FindAllStringSubmatch(l, -1) {
			table, ok := tables[m[2]]
			if !ok {
				continue
			}
			verb, access := m[1], AccessWrite
			if verb == "from" {
				verb, access = "select", AccessRead
			}
			if st, ok := emit("drizzle", "drizzle."+verb, access, i+1, true, table); ok {
				out = append(out, st)
			}
		}
		for _, m := range drizzleJoin.FindAllStringSubmatch(l, -1) {
			if table, ok := tables[m[2]]; ok {
				out = append(out, ormJoins("drizzle", []joinSite{{m[1], table, i + 1}}, true, nil)...)
			}
		}
	}
	return out
}
