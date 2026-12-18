package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// EF Core. A DbSet<T> property is a table: named by [Table("x")] on the
// entity or ToTable("x") in the model builder when stated, otherwise by the
// DbSet property's own name, which is EF Core's convention.

var (
	efDbSet     = relazy.New(`DbSet<(\w+)>\s+(\w+)`)
	efTableAttr = relazy.New(`\[\s*Table\(\s*"([^"]+)"`)
	efClass     = relazy.New(`\bclass\s+(\w+)`)
	efToTable   = relazy.New(`Entity<(\w+)>.*?\.ToTable\(\s*"([^"]+)"`)
)

var efMethods = ormMethods{
	read: methodSet("Where", "ToList", "ToListAsync", "First", "FirstOrDefault", "FirstOrDefaultAsync", "Single",
		"SingleOrDefault", "SingleOrDefaultAsync", "Any", "AnyAsync", "Count", "CountAsync", "Find", "FindAsync",
		"Select", "OrderBy", "Include", "AsNoTracking", "Include", "FirstAsync", "SingleAsync"),
	write: methodSet("Add", "AddAsync", "AddRange", "AddRangeAsync", "Remove", "RemoveRange", "Update", "UpdateRange",
		"ExecuteDelete", "ExecuteDeleteAsync", "ExecuteUpdate", "ExecuteUpdateAsync"),
}

func efCoreStatements(src string) []ORMStatement {
	if !ormGated(src, "Microsoft.EntityFrameworkCore", "DbContext") {
		return efCoreContextSites(src, nil)
	}
	lines := strings.Split(src, "\n")
	named := map[string]string{} // entity -> stated table
	pending := ""
	for i, l := range lines {
		if m := efToTable.FindStringSubmatch(l); m != nil {
			named[m[1]] = m[2]
		}
		if m := efTableAttr.FindStringSubmatch(l); m != nil {
			pending = m[1]
		}
		if c := efClass.FindStringSubmatch(l); c != nil && pending != "" {
			named[c[1]] = pending
			pending = ""
		} else if pending != "" && i > 0 && strings.TrimSpace(l) != "" && !strings.HasPrefix(strings.TrimSpace(l), "[") && efTableAttr.FindStringSubmatch(l) == nil {
			pending = ""
		}
	}
	var ents []ormEntity
	for i, l := range lines {
		m := efDbSet.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		e := ormEntity{receiver: m[2], line: i + 1, table: m[2], verb: "efcore.DbSet"}
		if t, ok := named[m[1]]; ok {
			e.table, e.certain = t, true
		}
		ents = append(ents, e)
	}
	local := map[string]bool{}
	for _, e := range ents {
		local[e.receiver] = true
	}
	out := append(ormDeclarations("efcore", ents), ormSites("efcore", lines, ents, efMethods)...)
	return append(out, efCoreContextSites(src, local)...)
}
