package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Rails schema and migrations. db/schema.rb and the files under db/migrate
// state the tables in Ruby, not SQL: `create_table "tags"` declares one, and
// add_column, add_index, drop_table and the rest work on one declared
// elsewhere. Without this a Rails table had no declaration at all unless a
// model class happened to exist for it (a join table never has one), and an
// ALTER in a migration was reported as a table another service owns.

var (
	railsSchemaCreate = relazy.New(`^create_table\s*\(?\s*[:"'](\w+)`)
	railsSchemaChange = relazy.New(`^(drop_table|change_table|rename_table|add_column|remove_column|remove_columns|rename_column|change_column|change_column_default|change_column_null|add_index|remove_index|rename_index|add_reference|remove_reference|add_belongs_to|remove_belongs_to|add_foreign_key|remove_foreign_key|add_timestamps|remove_timestamps)\s*\(?\s*[:"'](\w+)`)
	railsSchemaColumn = relazy.New(`^t\.(\w+)\s*\(?\s*[:"'](\w+)`)
	railsSchemaEnd    = relazy.New(`^end\b`)
)

// railsColumnless are the `t.` calls inside a create_table block whose first
// argument is not a column name.
var railsColumnless = map[string]bool{"index": true, "foreign_key": true, "check_constraint": true, "remove": true, "rename": true}

func railsSchemaStatements(src string) []ORMStatement {
	if !ormGated(src, "ActiveRecord::Schema", "ActiveRecord::Migration") {
		return nil
	}
	lines := strings.Split(src, "\n")
	var out []ORMStatement
	for i := 0; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if m := railsSchemaCreate.FindStringSubmatch(t); m != nil {
			st, ok := emit("activerecord", "activerecord.create_table", AccessDDL, i+1, true, m[1])
			if !ok {
				continue
			}
			if strings.HasSuffix(t, "|") || strings.Contains(t, " do ") {
				st.Columns = railsBlockColumns(lines, i+1)
			}
			out = append(out, st)
			continue
		}
		if m := railsSchemaChange.FindStringSubmatch(t); m != nil {
			if st, ok := emit("activerecord", "activerecord."+m[1], AccessDDL, i+1, true, m[2]); ok {
				st.Existing = true
				out = append(out, st)
			}
		}
	}
	return out
}

// railsBlockColumns reads the columns a create_table block states, up to the
// block's `end`.
func railsBlockColumns(lines []string, from int) []string {
	var cols []string
	for j := from; j < len(lines) && j < from+400; j++ {
		t := strings.TrimSpace(lines[j])
		if railsSchemaEnd.MatchString(t) {
			break
		}
		if t == "t.timestamps" || strings.HasPrefix(t, "t.timestamps ") || strings.HasPrefix(t, "t.timestamps(") {
			cols = append(cols, "created_at", "updated_at")
			continue
		}
		m := railsSchemaColumn.FindStringSubmatch(t)
		if m == nil || railsColumnless[m[1]] {
			continue
		}
		name := m[2]
		if m[1] == "references" || m[1] == "belongs_to" {
			name += "_id"
		}
		cols = append(cols, strings.ToLower(name))
	}
	return cols
}
