package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Kysely. A typed query builder: every query names its table as the string
// literal argument of selectFrom / insertInto / updateTable / deleteFrom, so a
// literal table is always certain and a table passed in a variable is not
// reported. db.schema.createTable declares; alterTable and dropTable work on a
// table declared elsewhere.

var (
	kyselyImport = relazy.New(`(?:require\s*\(\s*|from\s+)['"]kysely['"]`)
	kyselyQuery  = relazy.New(`\.\s*(selectFrom|insertInto|replaceInto|updateTable|deleteFrom|mergeInto)\s*\(\s*['"](?:\w+\.)?(\w+)(?:\s+as\s+\w+)?['"]`)
	kyselySchema = relazy.New(`\.schema\s*\.\s*(createTable|alterTable|dropTable)\s*\(\s*['"](?:\w+\.)?(\w+)['"]`)
)

func kyselyStatements(src string) []ORMStatement {
	if !kyselyImport.MatchString(src) {
		return nil
	}
	var out []ORMStatement
	lines := strings.Split(src, "\n")
	for i, l := range lines {
		if ormCommentLine(strings.TrimSpace(l)) {
			continue
		}
		for _, m := range kyselySchema.FindAllStringSubmatch(l, -1) {
			if st, ok := emit("kysely", "kysely."+m[1], AccessDDL, i+1, true, m[2]); ok {
				st.Existing = m[1] != "createTable"
				out = append(out, st)
			}
		}
		for _, m := range kyselyQuery.FindAllStringSubmatch(l, -1) {
			access := AccessWrite
			switch m[1] {
			case "selectFrom":
				access = AccessRead
			case "mergeInto":
				access = AccessReadWrite
			}
			if st, ok := emit("kysely", "kysely."+m[1], access, i+1, true, m[2]); ok {
				out = append(out, st)
			}
		}
	}
	for i, l := range lines {
		// A chain starts at the query, and its joins are the lines after.
		if ix := kyselyQuery.FindStringIndex(l); ix != nil && !ormCommentLine(strings.TrimSpace(l)) {
			out = append(out, ormJoins("kysely", chainJoins(lines, i, l[ix[1]:]), true, nil)...)
		}
	}
	return out
}
