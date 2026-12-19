package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Laravel migrations. `Schema::create('favorites', ...)` declares a table;
// Schema::table, drop, dropIfExists and rename work on one declared elsewhere.
// A pivot table has no Eloquent model, so the migration is the only place the
// repository states it.

var (
	laravelSchema = relazy.New(`\bSchema::(?:connection\([^)]*\)\s*->\s*)?(create|table|drop|dropIfExists|rename|dropColumns)\s*\(\s*['"]([\w.]+)['"]`)
	laravelColumn = relazy.New(`\$\w+\s*->\s*(\w+)\s*\(\s*(?:['"](\w+)['"])?`)
	laravelClose  = relazy.New(`^\}\s*\)\s*;`)
)

// laravelColumnless are Blueprint calls that name an index, a key or another
// table, not a column of this one.
var laravelColumnless = map[string]bool{
	"foreign": true, "index": true, "unique": true, "primary": true, "references": true, "on": true,
	"onDelete": true, "onUpdate": true, "dropColumn": true, "dropForeign": true, "dropIndex": true,
	"dropUnique": true, "dropPrimary": true, "renameColumn": true, "spatialIndex": true, "fullText": true,
	"engine": true, "charset": true, "collation": true, "comment": true, "after": true, "default": true,
	"constrained": true,
}

func laravelSchemaStatements(src string) []ORMStatement {
	if !strings.Contains(src, "Schema::") {
		return nil
	}
	lines := strings.Split(src, "\n")
	var out []ORMStatement
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if ormCommentLine(t) {
			continue
		}
		m := laravelSchema.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		name := m[2]
		if k := strings.LastIndexByte(name, '.'); k >= 0 {
			name = name[k+1:]
		}
		st, ok := emit("eloquent", "eloquent.Schema."+m[1], AccessDDL, i+1, true, name)
		if !ok {
			continue
		}
		st.Existing = m[1] != "create"
		if m[1] == "create" {
			st.Columns = laravelBlockColumns(lines, i+1)
		}
		out = append(out, st)
	}
	return out
}

func laravelBlockColumns(lines []string, from int) []string {
	var cols []string
	for j := from; j < len(lines) && j < from+400; j++ {
		t := strings.TrimSpace(lines[j])
		if laravelClose.MatchString(t) {
			break
		}
		if !strings.HasPrefix(t, "$") {
			continue
		}
		m := laravelColumn.FindStringSubmatch(t)
		if m == nil || laravelColumnless[m[1]] {
			continue
		}
		switch {
		case m[2] != "":
			cols = append(cols, strings.ToLower(m[2]))
		case m[1] == "timestamps" || m[1] == "timestampsTz" || m[1] == "nullableTimestamps":
			cols = append(cols, "created_at", "updated_at")
		case m[1] == "id":
			cols = append(cols, "id")
		case m[1] == "softDeletes" || m[1] == "softDeletesTz":
			cols = append(cols, "deleted_at")
		case m[1] == "rememberToken":
			cols = append(cols, "remember_token")
		}
	}
	return cols
}
