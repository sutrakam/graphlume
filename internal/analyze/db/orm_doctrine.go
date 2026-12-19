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

// A repository class names its entity in its constructor
// (`parent::__construct($registry, Post::class)`) or in the generic it
// extends (`@extends ServiceEntityRepository<Post>`); inside it, `$this->`
// query-builder and finder calls read that entity. The entity manager writes
// a variable whose class the file shows (`Post $post`, `$post = new Post()`).
var (
	doctrineRepoEntity = relazy.New(`parent::__construct\(\s*\$\w+\s*,\s*\\?(?:[\w\\]+\\)?(\w+)::class`)
	doctrineRepoDoc    = relazy.New(`@extends\s+\\?(?:[\w\\]+\\)?(?:ServiceEntityRepository|EntityRepository)<\s*\\?(?:[\w\\]+\\)?(\w+)\s*>`)
	doctrineThisCall   = relazy.New(`\$this\s*->\s*(createQueryBuilder|findBy|findOneBy|findAll|find|count|matching)\s*\(`)
	doctrineEMWrite    = relazy.New(`->\s*(persist|remove)\(\s*\$(\w+)\s*\)`)
	doctrineTypedVar   = relazy.New(`\b([A-Z]\w*)\s+\$(\w+)\b`)
	doctrineNewVar     = relazy.New(`\$(\w+)\s*=\s*new\s+\\?(?:[\w\\]+\\)?([A-Z]\w*)\b`)
)

func doctrineStatements(src string) []ORMStatement {
	if !ormGated(src, `Doctrine\ORM`, `Doctrine\Bundle`, `Doctrine\Persistence`) {
		return nil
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
			if !doctrineMethods.read[m[2]] {
				continue
			}
			e, ok := byName[m[1]]
			if !ok {
				// The entity lives in its own file: staged by its name.
				e = ormEntity{table: EntityRef(ormGuess, m[1]), certain: true}
			}
			if st, ok := emit("doctrine", "doctrine."+m[2], AccessRead, i+1, e.certain, e.table); ok {
				out = append(out, st)
			}
		}
	}
	tableOf := func(class string) (string, bool) {
		if e, ok := byName[class]; ok {
			return e.table, e.certain
		}
		return EntityRef(ormGuess, class), true
	}
	repoEntity := ""
	if m := doctrineRepoEntity.FindStringSubmatch(src); m != nil {
		repoEntity = m[1]
	} else if m := doctrineRepoDoc.FindStringSubmatch(src); m != nil {
		repoEntity = m[1]
	}
	varClass := map[string]string{}
	for _, m := range doctrineTypedVar.FindAllStringSubmatch(src, -1) {
		varClass[m[2]] = m[1]
	}
	for _, m := range doctrineNewVar.FindAllStringSubmatch(src, -1) {
		varClass[m[1]] = m[2]
	}
	for i, l := range lines {
		if ormCommentLine(strings.TrimSpace(l)) {
			continue
		}
		if repoEntity != "" {
			for _, m := range doctrineThisCall.FindAllStringSubmatch(l, -1) {
				t, certain := tableOf(repoEntity)
				if st, ok := emit("doctrine", "doctrine."+m[1], AccessRead, i+1, certain, t); ok {
					out = append(out, st)
				}
			}
		}
		for _, m := range doctrineEMWrite.FindAllStringSubmatch(l, -1) {
			class, ok := varClass[m[2]]
			if !ok {
				continue
			}
			t, certain := tableOf(class)
			if st, ok := emit("doctrine", "doctrine."+m[1], AccessWrite, i+1, certain, t); ok {
				out = append(out, st)
			}
		}
	}
	return out
}
