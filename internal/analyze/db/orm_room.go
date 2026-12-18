package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Android Room. `@Entity(tableName = "task")` states the table; a bare
// @Entity names it after the class, which is Room's rule and a convention
// here. A DAO's @Query is SQL and is read as SQL; @Insert, @Update, @Delete
// and @Upsert carry no SQL and name the table through the entity type of the
// method's parameter. That entity is usually declared in another file, so the
// access is staged as a reference to the class (model.EntityRef) for the
// whole-run pass to resolve.

var (
	roomEntity    = relazy.New(`@Entity\b\s*(\([^)]*\))?\s*(?:@\w+(?:\([^)]*\))?\s*)*(?:(?:public|internal|private|final|open|abstract|data)\s+)*class\s+(\w+)`)
	roomTableName = relazy.New(`\btableName\s*=\s*"([^"]+)"`)
	roomWrite     = relazy.New(`@(Insert|Update|Delete|Upsert)\b\s*(?:\([^)]*\))?\s*(?:@\w+(?:\([^)]*\))?\s*)*[^(\n]*?\b(\w+)\s*\(([^)]*)\)`)
	roomParamType = relazy.New(`(?:[:<]\s*|\b)([A-Z]\w*)\s*(?:>|\?|\.\.\.|\[\]|,|\s+\w+\s*$|$)`)
)

// roomContainers are the generic and built-in types that wrap an entity in a
// DAO parameter.
var roomContainers = map[string]bool{
	"List": true, "Set": true, "Collection": true, "Iterable": true, "Array": true, "MutableList": true,
	"ArrayList": true, "String": true, "Int": true, "Long": true, "Integer": true, "Boolean": true,
}

func roomStatements(src string) []ORMStatement {
	if !strings.Contains(src, "androidx.room") {
		return nil
	}
	var out []ORMStatement
	local := map[string]mapping{}
	for _, ix := range roomEntity.FindAllStringSubmatchIndex(src, -1) {
		class := src[ix[4]:ix[5]]
		mp := mapping{table: class}
		if ix[2] >= 0 {
			if t := roomTableName.FindStringSubmatch(src[ix[2]:ix[3]]); t != nil {
				mp = mapping{table: t[1], certain: true}
			}
		}
		local[class] = mp
		line := 1 + strings.Count(src[:ix[4]], "\n")
		if st, ok := emit("room", "room.Entity", AccessDDL, line, mp.certain, mp.table); ok {
			out = append(out, st)
		}
	}
	for _, ix := range roomWrite.FindAllStringSubmatchIndex(src, -1) {
		entity := roomEntityParam(src[ix[6]:ix[7]])
		if entity == "" {
			continue
		}
		table, certain := model.EntityRef("", entity), true
		if mp, ok := local[entity]; ok {
			table, certain = mp.table, mp.certain
		}
		// The method's own line, so the access belongs to the method.
		line := 1 + strings.Count(src[:ix[4]], "\n")
		st, ok := emit("room", "room."+src[ix[2]:ix[3]], AccessWrite, line, certain, table)
		if !ok {
			continue
		}
		out = append(out, st)
	}
	return out
}

// roomEntityParam picks the entity type out of a DAO method's parameter list:
// `task: LocalTask`, `tasks: List<LocalTask>`, `vararg t: LocalTask`,
// `LocalTask... tasks`.
func roomEntityParam(params string) string {
	for _, p := range strings.Split(params, ",") {
		for _, m := range roomParamType.FindAllStringSubmatch(strings.TrimSpace(p), -1) {
			if !roomContainers[m[1]] {
				return m[1]
			}
		}
	}
	return ""
}
