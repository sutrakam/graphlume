package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// TypeORM. `@Entity("people")` (or `@Entity({ name: "people" })`) states the
// table; a bare `@Entity()` takes the snake_cased class name, TypeORM's
// default naming strategy, and is not certain. Query sites go through a
// repository: a `Repository<T>` typed property or a getRepository(T) value.

var (
	typeormEntity   = relazy.New(`^@Entity\s*\((.*)\)`)
	typeormName     = relazy.New(`^\s*["']([^"']+)["']|\bname\s*:\s*["']([^"']+)["']`)
	typeormClass    = relazy.New(`\bclass\s+(\w+)`)
	typeormRepoType = relazy.New(`(\w+)\s*[:=]\s*(?:readonly\s+)?Repository<(\w+)>`)
	typeormRepoVar  = relazy.New(`(\w+)\s*=\s*[\w.]*getRepository\(\s*(\w+)\s*\)`)
	typeormDirect   = relazy.New(`getRepository\(\s*(\w+)\s*\)`)
	tsNamedImport   = relazy.New(`(?s)\bimport\s+(?:type\s+)?\{([^}]*)\}\s*from\s*['"]([^'"]+)['"]`)
)

var typeormMethods = ormMethods{
	read:  methodSet("find", "findOne", "findBy", "findOneBy", "findAndCount", "findOneOrFail", "findOneByOrFail", "count", "countBy", "exist", "exists", "createQueryBuilder"),
	write: methodSet("save", "insert", "update", "delete", "remove", "softDelete", "softRemove", "upsert", "restore", "clear"),
}

func typeORMStatements(src string) []ORMStatement {
	if !strings.Contains(src, "typeorm") {
		return nil
	}
	lines := strings.Split(src, "\n")
	byClass := map[string]ormEntity{}
	var classes []ormEntity
	for i, l := range lines {
		m := typeormEntity.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		cls, at := "", 0
		for j := i; j < len(lines) && j <= i+4; j++ {
			if c := typeormClass.FindStringSubmatch(lines[j]); c != nil {
				cls, at = c[1], j
				break
			}
		}
		if cls == "" {
			continue
		}
		// On the class's own line, inside the class symbol, so the whole-run
		// pass can find the class a declared table belongs to.
		e := ormEntity{receiver: cls, line: at + 1, table: snakeCase(cls), verb: "typeorm.entity"}
		if n := typeormName.FindStringSubmatch(m[1]); n != nil {
			e.table, e.certain = n[1]+n[2], true
		}
		byClass[cls] = e
		classes = append(classes, e)
	}
	// An entity declared in another file and imported by name: the service
	// that holds its repository is rarely the entity's file. Staged as a
	// reference to the class, bound by the whole-run pass to the table the
	// entity's own file declares.
	for name, imp := range tsImports(src) {
		if _, ok := byClass[name]; !ok && isTypeName(name) {
			byClass[name] = ormEntity{receiver: name, table: EntityRef(imp.module, imp.name), certain: true}
		}
	}
	if len(byClass) == 0 {
		return nil
	}
	var recv []ormEntity
	for _, l := range lines {
		for _, re := range []*relazy.Regexp{typeormRepoType, typeormRepoVar} {
			for _, m := range re.FindAllStringSubmatch(l, -1) {
				if e, ok := byClass[m[2]]; ok {
					e.receiver = m[1]
					recv = append(recv, e)
				}
			}
		}
		for _, m := range typeormDirect.FindAllStringSubmatch(l, -1) {
			if e, ok := byClass[m[1]]; ok {
				e.receiver = "getRepository(" + m[1] + ")"
				recv = append(recv, e)
			}
		}
	}
	return append(ormDeclarations("typeorm", classes), ormSites("typeorm", lines, recv, typeormMethods)...)
}

// tsImports reads `import { A, B as C } from "m"` into local name ->
// (module specifier, exported name).
func tsImports(src string) map[string]pyImport {
	out := map[string]pyImport{}
	for _, m := range tsNamedImport.FindAllStringSubmatch(src, -1) {
		for _, part := range strings.Split(m[1], ",") {
			f := strings.Fields(strings.TrimPrefix(strings.TrimSpace(part), "type "))
			switch {
			case len(f) == 1:
				out[f[0]] = pyImport{module: m[2], name: f[0]}
			case len(f) == 3 && f[1] == "as":
				out[f[2]] = pyImport{module: m[2], name: f[0]}
			}
		}
	}
	return out
}
