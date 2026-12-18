package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// SQLModel. A class is a table only when its class statement says
// `table=True`; the same class without it is a request or response schema.
// The table is `__tablename__` when the body states it, otherwise SQLModel
// lower-cases the class name, which is a convention and so never certain.

var (
	sqlmodelImport    = relazy.New(`(?m)^\s*(?:from\s+sqlmodel\b|import\s+sqlmodel\b)`)
	sqlmodelClass     = relazy.New(`^class\s+(\w+)\s*\(([^)]*)\)\s*:`)
	sqlmodelTableTrue = relazy.New(`\btable\s*=\s*True\b`)
	sqlmodelTableName = relazy.New(`^__tablename__\s*(?::[^=]+)?=\s*["']([\w.]+)["']`)
)

func sqlModelStatements(src string) []ORMStatement {
	if !sqlmodelImport.MatchString(src) {
		return nil
	}
	lines := strings.Split(src, "\n")
	var ents []ormEntity
	for i, l := range lines {
		head := l
		// A class statement whose bases wrap onto following lines.
		if strings.HasPrefix(l, "class ") && !strings.Contains(l, ")") {
			for j := i + 1; j < len(lines) && j <= i+6; j++ {
				head += " " + strings.TrimSpace(lines[j])
				if strings.Contains(lines[j], ")") {
					break
				}
			}
		}
		m := sqlmodelClass.FindStringSubmatch(head)
		if m == nil || !sqlmodelTableTrue.MatchString(m[2]) {
			continue
		}
		e := ormEntity{receiver: m[1], line: i + 1, table: strings.ToLower(m[1]), verb: "sqlmodel.model"}
		for _, b := range ormBody(lines, i, pyAnyClass) {
			if t := sqlmodelTableName.FindStringSubmatch(strings.TrimSpace(b)); t != nil {
				e.table, e.certain = t[1], true
			}
		}
		ents = append(ents, e)
	}
	return ormDeclarations("sqlmodel", ents)
}
