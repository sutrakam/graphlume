package db

import (
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/relazy"
)

// Sequelize. `tableName` in the model's options states the table; otherwise
// Sequelize pluralises the model name, which `freezeTableName` turns off, so
// the convention is never certain.

var (
	seqDefine    = relazy.New(`(\w+)\s*=\s*\w+\.define\(\s*["'](\w+)["']`)
	seqClass     = relazy.New(`\bclass\s+(\w+)\s+extends\s+(?:Sequelize\.)?Model\b`)
	seqInit      = relazy.New(`^(\w+)\.init\(`)
	seqTableName = relazy.New(`\btableName\s*:\s*["']([^"']+)["']`)
)

var sequelizeMethods = ormMethods{
	read:  methodSet("findAll", "findOne", "findByPk", "findAndCountAll", "count", "max", "min", "sum"),
	write: methodSet("create", "bulkCreate", "update", "destroy", "upsert", "increment", "decrement", "truncate"),
	both:  methodSet("findOrCreate"),
}

func sequelizeStatements(src string) []ORMStatement {
	if !strings.Contains(src, "sequelize") {
		return nil
	}
	lines := strings.Split(src, "\n")
	// The statement a model is declared in, to its closing line.
	window := func(i int) string {
		end := i + 1
		for end < len(lines) && end < i+40 && !strings.HasPrefix(strings.TrimSpace(lines[end]), "const ") &&
			!strings.HasPrefix(strings.TrimSpace(lines[end]), "async ") && !strings.HasPrefix(strings.TrimSpace(lines[end]), "class ") {
			end++
		}
		return strings.Join(lines[i:end], "\n")
	}
	var ents []ormEntity
	for i, l := range lines {
		var recv, model string
		if m := seqDefine.FindStringSubmatch(l); m != nil {
			recv, model = m[1], m[2]
		} else if m := seqInit.FindStringSubmatch(strings.TrimSpace(l)); m != nil && seqClassDeclared(lines, m[1]) {
			recv, model = m[1], m[1]
		}
		if recv == "" {
			continue
		}
		e := ormEntity{receiver: recv, line: i + 1, table: pluralise(model), verb: "sequelize.define"}
		if t := seqTableName.FindStringSubmatch(window(i)); t != nil {
			e.table, e.certain = t[1], true
		}
		ents = append(ents, e)
	}
	return append(ormDeclarations("sequelize", ents), ormSites("sequelize", lines, ents, sequelizeMethods)...)
}

func seqClassDeclared(lines []string, name string) bool {
	for _, l := range lines {
		if m := seqClass.FindStringSubmatch(l); m != nil && m[1] == name {
			return true
		}
	}
	return false
}
