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
	// knexSchemaRoot is the schema builder reached from a value named knex,
	// which is how a migration receives it (`exports.up = function (knex)`):
	// such a file imports nothing. The builder call may sit on a later line.
	knexSchemaRoot = relazy.New(`\bknex\s*\.\s*schema\b`)
	// knexParam is knex taken as a parameter: `function (knex)`, `(knex) =>`,
	// `async up(knex, Promise)`. A local `const knex = require('./cache')` is
	// some other module's value and proves nothing.
	knexParam = relazy.New(`[(,]\s*knex\s*[,)]|\bknex\s*=>`)
	// knexSchemaStep is one call of a schema builder chain. A chain creates
	// several tables, each call on its own line, and only the first follows
	// `.schema` directly.
	knexSchemaStep = relazy.New(`\.\s*(createTable|createTableIfNotExists|alterTable|dropTable|dropTableIfExists|renameTable)\s*\(\s*['"](?:\w+\.)?(\w+)['"]`)
	knexCall       = relazy.New(`([A-Za-z_$][\w$]*)\s*\(\s*['"](?:\w+\.)?(\w+)(?:\s+as\s+\w+)?['"]\s*\)`)
	knexFromInto   = relazy.New(`\.\s*(from|into)\s*\(\s*['"](?:\w+\.)?(\w+)(?:\s+as\s+\w+)?['"]\s*\)`)
)

var knexMethods = ormMethods{
	read: methodSet("where", "orWhere", "whereIn", "whereNot", "first", "select", "pluck", "count", "join",
		"leftJoin", "orderBy", "limit", "offset", "sum", "max", "min", "avg", "groupBy"),
	write: methodSet("insert", "update", "del", "delete", "truncate", "increment", "decrement", "upsert"),
}

func knexStatements(src string) []ORMStatement {
	if !knexImport.MatchString(src) {
		if knexParam.MatchString(src) && knexSchemaRoot.MatchString(src) {
			return knexSchemaStatements(src, nil)
		}
		return knexImportedSites(src)
	}
	recv := map[string]bool{"knex": true}
	for _, m := range knexInstance.FindAllStringSubmatch(src, -1) {
		recv[m[1]] = true
	}
	lines := strings.Split(src, "\n")
	var out []ORMStatement
	schemaSeen := map[int]bool{}
	for i, l := range lines {
		if ormCommentLine(strings.TrimSpace(l)) {
			continue
		}
		for _, m := range knexSchema.FindAllStringSubmatch(l, -1) {
			if st, ok := emit("knex", "knex."+m[1], AccessDDL, i+1, true, m[2]); ok {
				st.Existing = !strings.HasPrefix(m[1], "createTable")
				out = append(out, st)
				schemaSeen[i+1] = true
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
			out = append(out, ormJoins("knex", chainJoins(lines, i, chain), true, nil)...)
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
		if ix := knexFromInto.FindStringIndex(l); ix != nil {
			out = append(out, ormJoins("knex", chainJoins(lines, i, l[ix[1]:]), true, nil)...)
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
	if knexSchemaRoot.MatchString(src) || strings.Contains(src, ".schema") {
		out = append(out, knexSchemaStatements(src, schemaSeen)...)
	}
	return out
}

// knexSchemaStatements reads a schema builder chain whose calls are spread
// over lines:
//
//	return knex.schema
//	  .createTable("users", ...)
//	  .createTable("articles", ...)
//
// seen holds the lines a same-line `.schema.createTable(` already reported.
func knexSchemaStatements(src string, seen map[int]bool) []ORMStatement {
	var out []ORMStatement
	for _, ix := range knexSchemaStep.FindAllStringSubmatchIndex(src, -1) {
		line := 1 + strings.Count(src[:ix[2]], "\n")
		if seen[line] {
			continue
		}
		start := strings.LastIndexByte(src[:ix[2]], '\n') + 1
		if ormCommentLine(strings.TrimSpace(src[start:ix[2]])) {
			continue
		}
		verb := src[ix[2]:ix[3]]
		if st, ok := emit("knex", "knex."+verb, AccessDDL, line, true, src[ix[4]:ix[5]]); ok {
			st.Existing = !strings.HasPrefix(verb, "createTable")
			out = append(out, st)
		}
	}
	return out
}

// knexImportedSites reads `db("tags").pluck("name")` where `db` is a name
// the file imports from another module of the repository: one module makes
// the knex instance and every controller requires it. The table is the
// literal; what the file cannot show is that the imported name is a knex
// instance, so the access is staged with the module it came from and counts
// only when that module itself imports knex (internal/registry).
func knexImportedSites(src string) []ORMStatement {
	imports := jsLocalImports(src)
	if len(imports) == 0 {
		return nil
	}
	lines := strings.Split(src, "\n")
	var out []ORMStatement
	for i, l := range lines {
		if ormCommentLine(strings.TrimSpace(l)) {
			continue
		}
		for _, ix := range knexCall.FindAllStringSubmatchIndex(l, -1) {
			if ix[0] > 0 && (l[ix[0]-1] == '.' || isWordByte(l[ix[0]-1])) {
				continue
			}
			imp, ok := imports[l[ix[2]:ix[3]]]
			if !ok {
				continue
			}
			chain := l[ix[1]:]
			out = append(out, ormJoins("knex", chainJoins(lines, i, chain), true, func(table string) string {
				return EntityRef(imp.module, table)
			})...)
			for j := i + 1; j < len(lines) && j <= i+5; j++ {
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
			if st, ok := emit("knex", "knex."+method, access, i+1, true, EntityRef(imp.module, l[ix[4]:ix[5]])); ok {
				out = append(out, st)
			}
		}
	}
	return out
}
