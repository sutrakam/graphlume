package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Exposed (Kotlin). A table is an `object` extending Table or one of the
// IdTable variants; the constructor's string argument states the name. With
// no argument Exposed uses the object's simple name with a trailing "Table"
// removed, which is a convention and so never certain. A query site is a call
// on a declared table object: `Users.selectAll()`, `Users.insert { }`.

var exposedTable = relazy.New(`^(?:(?:private|internal|public)\s+)?object\s+(\w+)\s*:\s*(?:Table|IntIdTable|LongIdTable|UUIDTable|UIntIdTable|ULongIdTable|CompositeIdTable|IdTable<[^>]*>)\s*\(\s*(?:(?:name\s*=\s*)?"([^"]+)")?`)

var exposedMethods = ormMethods{
	read: methodSet("select", "selectAll", "selectBatched", "slice", "exists"),
	write: methodSet("insert", "insertAndGetId", "insertIgnore", "batchInsert", "update", "deleteWhere",
		"deleteAll", "upsert", "batchUpsert", "replace"),
}

func exposedStatements(src string) []ORMStatement {
	if !strings.Contains(src, "org.jetbrains.exposed") {
		return nil
	}
	lines := strings.Split(src, "\n")
	var ents []ormEntity
	for i, l := range lines {
		m := exposedTable.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		e := ormEntity{receiver: m[1], line: i + 1, table: strings.TrimSuffix(m[1], "Table"), verb: "exposed.table"}
		if m[2] != "" {
			e.table, e.certain = m[2], true
		}
		ents = append(ents, e)
	}
	local := map[string]bool{}
	for _, e := range ents {
		local[e.receiver] = true
	}
	out := append(ormDeclarations("exposed", ents), ormSites("exposed", lines, ents, exposedMethods)...)
	// A table object declared in another file (`Wishlists.deleteWhere { }`
	// in the DAO), staged by the object's name.
	return append(out, ormGuessSites("exposed", lines, local, ".", exposedMethods)...)
}
