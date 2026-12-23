package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// SeaORM. An entity module states its table in `#[sea_orm(table_name = "x")]`
// on the Model, so a declaration is always certain. Queries go through the
// module's `Entity`: `Entity::find()`, `Entity::delete_by_id(..)`. A query
// site is only attributed when the file declares exactly one table, because a
// bare `Entity` then can mean nothing else.

var (
	seaTable = relazy.New(`#\[sea_orm\([^\]]*\btable_name\s*=\s*"([^"]+)"`)
	seaCall  = relazy.New(`\bEntity::(find|find_by_id|insert|insert_many|update|update_many|delete|delete_many|delete_by_id)\b`)
)

func seaORMStatements(src string) []ORMStatement {
	if !ormGated(src, "use sea_orm", "sea_orm::") {
		return nil
	}
	lines := strings.Split(src, "\n")
	var out []ORMStatement
	var declared []string
	for i, l := range lines {
		if m := seaTable.FindStringSubmatch(l); m != nil {
			declared = append(declared, m[1])
			if st, ok := emit("seaorm", "seaorm.entity", AccessDDL, i+1, true, m[1]); ok {
				out = append(out, st)
			}
		}
	}
	if len(declared) != 1 {
		return out
	}
	for i, l := range lines {
		if ormCommentLine(strings.TrimSpace(l)) {
			continue
		}
		for _, m := range seaCall.FindAllStringSubmatch(l, -1) {
			access := AccessWrite
			if strings.HasPrefix(m[1], "find") {
				access = AccessRead
			}
			if st, ok := emit("seaorm", "seaorm."+m[1], access, i+1, true, declared[0]); ok {
				out = append(out, st)
			}
		}
	}
	return out
}
