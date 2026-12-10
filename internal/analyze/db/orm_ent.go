package db

import (
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/relazy"
)

// Ent. A schema type embeds ent.Schema; its table is the entsql.Annotation
// Table when stated, otherwise Ent's pluralised snake_cased type name, which
// is never certain. Queries go through the generated client: `client.User.Query()`.

var (
	entSchema    = relazy.New(`^type\s+(\w+)\s+struct\s*\{\s*(?:ent\.Schema)?`)
	entAnnotFunc = relazy.New(`^func\s*\(\s*(\w+)\s*\)\s*Annotations\(`)
	entTable     = relazy.New(`Table:\s*"([^"]+)"`)
	entClient    = relazy.New(`\b\w+\.([A-Z]\w*)\.(?:Query|Create|CreateBulk|Update|UpdateOne|UpdateOneID|Delete|DeleteOne|DeleteOneID|Get)\(`)
)

var entMethods = ormMethods{
	read:  methodSet("Query", "Get"),
	write: methodSet("Create", "CreateBulk", "Update", "UpdateOne", "UpdateOneID", "Delete", "DeleteOne", "DeleteOneID"),
}

func entStatements(src string) []ORMStatement {
	if !ormGated(src, "entgo.io/ent", "ent.Client", "ent.Tx") {
		return nil
	}
	lines := strings.Split(src, "\n")
	tables := map[string]ormEntity{}
	var ents []ormEntity
	for i, l := range lines {
		m := entSchema.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		if !strings.Contains(l, "ent.Schema") && (i+2 >= len(lines) || !strings.Contains(lines[i+1]+lines[i+2], "ent.Schema")) {
			continue
		}
		e := ormEntity{receiver: m[1], line: i + 1, table: pluralise(snakeCase(m[1])), verb: "ent.schema"}
		tables[m[1]] = e
		ents = append(ents, e)
	}
	declared := len(ents)
	for i, l := range lines {
		a := entAnnotFunc.FindStringSubmatch(l)
		if a == nil {
			continue
		}
		recvType := strings.Fields(strings.TrimPrefix(l, "func"))[0]
		recvType = strings.Trim(recvType, "()*")
		end := i + 8
		if end > len(lines) {
			end = len(lines)
		}
		for _, b := range lines[i:end] {
			if t := entTable.FindStringSubmatch(b); t != nil {
				for k := range ents[:declared] {
					if ents[k].receiver == recvType {
						ents[k].table, ents[k].certain = t[1], true
						tables[recvType] = ents[k]
					}
				}
				break
			}
		}
	}
	out := ormDeclarations("ent", ents[:declared])
	// Client use in a file that declares no schema: the table follows the
	// type name by convention.
	recv := append([]ormEntity(nil), ents...)
	for _, l := range lines {
		for _, m := range entClient.FindAllStringSubmatch(l, -1) {
			if _, ok := tables[m[1]]; !ok {
				e := ormEntity{receiver: m[1], table: pluralise(snakeCase(m[1]))}
				tables[m[1]] = e
				recv = append(recv, e)
			}
		}
	}
	return append(out, ormSites("ent", lines, recv, entMethods)...)
}
