package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

var (
	doctrineParentRepo = relazy.New(`parent::__construct\(\s*\$\w+\s*,\s*\\?(?:[\w\\]+\\)?(\w+)::class\s*\)`)
	doctrineThis       = relazy.New(`\$this\s*->\s*(find|findBy|findOneBy|findAll|count|matching|createQueryBuilder)\s*\(`)
	doctrineNewVar     = relazy.New(`\$(\w+)\s*=\s*new\s+\\?(?:[\w\\]+\\)?(\w+)\s*\(`)
	doctrineTypedVar   = relazy.New(`\b([A-Z]\w*)\s+\$(\w+)\b`)
	doctrineWrite      = relazy.New(`->\s*(persist|remove)\s*\(\s*\$(\w+)\s*\)`)
)

var doctrineMethodsAll = ormMethods{
	read: methodSet("find", "findBy", "findOneBy", "findAll", "count", "matching", "createQueryBuilder"),
}

// doctrineCrossFile reads the Doctrine uses of an entity declared elsewhere:
// a repository's own queries (`$this->createQueryBuilder`) once its
// constructor names the entity (`parent::__construct($registry, Post::class)`),
// `getRepository(Post::class)->findBy(...)`, and `persist($post)` /
// `remove($post)` on a variable built as or typed as the entity. local holds
// the entities this file declares, by class.
func doctrineCrossFile(src string, local map[string]ormEntity) []ORMStatement {
	imports := phpImports(src)
	entity := func(class string) (string, bool, bool) {
		if e, ok := local[class]; ok {
			return e.table, e.certain, true
		}
		if imp, ok := imports[class]; ok {
			return EntityRef(imp.module, imp.name), true, true
		}
		return "", false, false
	}
	lines := strings.Split(src, "\n")
	var out []ORMStatement
	// A repository of an entity: its own queries read the entity's table.
	if m := doctrineParentRepo.FindStringSubmatch(src); m != nil {
		if table, certain, ok := entity(m[1]); ok {
			for i, l := range lines {
				if ormCommentLine(strings.TrimSpace(l)) {
					continue
				}
				for _, q := range doctrineThis.FindAllStringSubmatch(l, -1) {
					if st, ok := emit("doctrine", "doctrine."+q[1], AccessRead, i+1, certain, table); ok {
						out = append(out, st)
					}
				}
			}
		}
	}
	vars := map[string]string{}
	for _, l := range lines {
		for _, m := range doctrineTypedVar.FindAllStringSubmatch(l, -1) {
			vars[m[2]] = m[1]
		}
		for _, m := range doctrineNewVar.FindAllStringSubmatch(l, -1) {
			vars[m[1]] = m[2]
		}
	}
	for i, l := range lines {
		if ormCommentLine(strings.TrimSpace(l)) {
			continue
		}
		for _, m := range doctrineRepo.FindAllStringSubmatch(l, -1) {
			if _, isLocal := local[m[1]]; isLocal || !doctrineMethodsAll.read[m[2]] {
				continue // a local entity's repository is read by doctrineStatements
			}
			if table, certain, ok := entity(m[1]); ok {
				if st, ok := emit("doctrine", "doctrine."+m[2], AccessRead, i+1, certain, table); ok {
					out = append(out, st)
				}
			}
		}
		for _, m := range doctrineWrite.FindAllStringSubmatch(l, -1) {
			if table, certain, ok := entity(vars[m[2]]); ok {
				if st, ok := emit("doctrine", "doctrine."+m[1], AccessWrite, i+1, certain, table); ok {
					out = append(out, st)
				}
			}
		}
	}
	return out
}
