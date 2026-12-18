package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// efContextProp is `<receiver>.<Property>` where the receiver is named like a
// DbContext (`context`, `db`, `_dbContext`, `ctx`) and the property is
// capitalised, as a DbSet is.
var efContextProp = relazy.New(`\b(_?(?:[a-z]\w*)?(?:[Cc]ontext|[Dd]b|ctx))\s*\.\s*([A-Z]\w*)\s*\.`)

// efCoreContextSites reads LINQ and change-tracking calls on a DbSet of a
// context declared in another file: `context.Articles.FirstAsync(...)`,
// `db.Todos.Add(todo)`. The property is staged by name (EntityModuleEFCore);
// the whole-run pass keeps it only when some DbContext declares that DbSet.
// local holds the DbSet properties this file declares.
func efCoreContextSites(src string, local map[string]bool) []ORMStatement {
	if !strings.Contains(src, "Microsoft.EntityFrameworkCore") && !strings.Contains(src, "DbContext") {
		return nil
	}
	seen := map[string]bool{}
	var ents []ormEntity
	for _, m := range efContextProp.FindAllStringSubmatch(src, -1) {
		recv := m[1] + "." + m[2]
		if local[m[2]] || seen[recv] {
			continue
		}
		seen[recv] = true
		ents = append(ents, ormEntity{receiver: recv, table: model.EntityRef(model.EntityModuleEFCore, m[2]), certain: true})
	}
	if len(ents) == 0 {
		return nil
	}
	return ormSites("efcore", strings.Split(src, "\n"), ents, efMethods)
}
