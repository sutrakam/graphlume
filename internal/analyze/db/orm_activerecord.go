package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// ActiveRecord. `self.table_name = "x"` states the table; otherwise Rails
// pluralises the snake_cased class name, which is configurable and so never
// certain.

var (
	arClass     = relazy.New(`^class\s+(\w+)\s*<\s*(?:ApplicationRecord|ActiveRecord::Base)\b`)
	arTableName = relazy.New(`^self\.table_name\s*=\s*["':]([\w.]+)["']?`)
	rbClassLine = relazy.New(`^class\s+\w+`)
)

var arMethods = ormMethods{
	read: methodSet("where", "find", "find_by", "all", "count", "pluck", "first", "last", "exists", "select", "order",
		"joins", "includes", "take", "find_each", "sum", "maximum", "minimum", "average", "limit"),
	write: methodSet("create", "update", "update_all", "delete", "delete_all", "destroy", "destroy_all", "insert",
		"insert_all", "upsert", "upsert_all", "update_column", "update_columns", "increment_counter"),
	both: methodSet("find_or_create_by", "first_or_create"),
}

func activeRecordStatements(path, src string) []ORMStatement {
	if !ormGated(src, "ApplicationRecord", "ActiveRecord::Base") {
		return railsConstantSites(path, src, nil)
	}
	lines := strings.Split(src, "\n")
	var ents []ormEntity
	for i, l := range lines {
		m := arClass.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		e := ormEntity{receiver: m[1], line: i + 1, table: pluralise(snakeCase(m[1])), verb: "activerecord.model"}
		for _, b := range ormBody(lines, i, rbClassLine) {
			if t := arTableName.FindStringSubmatch(strings.TrimSpace(b)); t != nil {
				e.table, e.certain = t[1], true
			}
		}
		ents = append(ents, e)
	}
	local := map[string]bool{}
	for _, e := range ents {
		local[e.receiver] = true
	}
	out := append(ormDeclarations("activerecord", ents), ormSites("activerecord", lines, ents, arMethods)...)
	return append(out, railsConstantSites(path, src, local)...)
}
