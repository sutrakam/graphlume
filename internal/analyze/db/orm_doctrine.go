package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Doctrine ORM. An entity is a class carrying `#[ORM\Entity]` (PHP 8
// attributes) or `@ORM\Entity` (a docblock annotation). `#[ORM\Table(name:
// 'x')]` / `@ORM\Table(name="x")` states the table; otherwise the table comes
// from the configured naming strategy — Symfony's recipe sets the underscore
// strategy, which snake_cases the short class name — and is never certain.
// A query site is `getRepository(Entity::class)->method()` for an entity the
// same file declares.

var (
	doctrineEntity = relazy.New(`(?:#\[|@)(?:ORM\\)?Entity\b`)
	doctrineTable  = relazy.New(`(?:#\[|@)(?:ORM\\)?Table\s*\(\s*name\s*[:=]\s*["']([^"']+)["']`)
	doctrineClass  = relazy.New(`^(?:(?:final|abstract|readonly)\s+)*class\s+(\w+)`)
	doctrineRepo   = relazy.New(`getRepository\(\s*\\?(?:[\w\\]+\\)?(\w+)::class\s*\)\s*->\s*(\w+)`)
)

var doctrineMethods = ormMethods{
	read: methodSet("find", "findBy", "findOneBy", "findAll", "count", "matching", "createQueryBuilder"),
}

func doctrineStatements(src string) []ORMStatement {
	if !strings.Contains(src, `Doctrine\`) {
		return nil
	}
	if !strings.Contains(src, `Doctrine\ORM`) {
		return doctrineCrossFile(src, nil)
	}
	lines := strings.Split(src, "\n")
	var ents []ormEntity
	entity, table := false, ""
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if doctrineEntity.MatchString(t) {
			entity = true
		}
		if m := doctrineTable.FindStringSubmatch(t); m != nil {
			table = m[1]
		}
		m := doctrineClass.FindStringSubmatch(t)
		if m == nil {
			continue
		}
		if entity {
			e := ormEntity{receiver: m[1], line: i + 1, table: snakeCase(m[1]), verb: "doctrine.entity"}
			if table != "" {
				e.table, e.certain = table, true
			}
			ents = append(ents, e)
		}
		entity, table = false, ""
	}
	out := ormDeclarations("doctrine", ents)
	byName := map[string]ormEntity{}
	for _, e := range ents {
		byName[e.receiver] = e
	}
	for i, l := range lines {
		if ormCommentLine(strings.TrimSpace(l)) {
			continue
		}
		for _, m := range doctrineRepo.FindAllStringSubmatch(l, -1) {
			e, ok := byName[m[1]]
			if !ok || !doctrineMethods.read[m[2]] {
				continue
			}
			if st, ok := emit("doctrine", "doctrine."+m[2], AccessRead, i+1, e.certain, e.table); ok {
				out = append(out, st)
			}
		}
	}
	return append(out, doctrineCrossFile(src, byName)...)
}
