package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// EF Core. A DbSet<T> property is a table: named by [Table("x")] on the
// entity or ToTable("x") in the model builder when stated, otherwise by the
// DbSet property's own name, which is EF Core's convention.

var (
	// A DbSet property (`public DbSet<Article> Articles { get; set; }`, `=>
	// Set<Article>()`), not a parameter of that type (`this DbSet<Article>
	// articles`), which declares nothing.
	efDbSet     = relazy.New(`DbSet<(\w+)>\s+(\w+)\s*(?:\{|=>|=|;)`)
	efContext   = relazy.New(`\b\w*(?:Context|DbContext)\s+(\w+)\s*[,)=;{]`)
	efSetOf     = relazy.New(`\.\s*Set<(\w+)>\s*\(\s*\)`)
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
		return efContextSites(src, nil, false)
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
	return append(out, efContextSites(src, local, true)...)
}

// efContextNames are what a DbContext is called when the file does not show
// its type on the same name (a field assigned in a constructor).
var efContextNames = []string{"context", "_context", "db", "_db", "dbContext", "_dbContext", "ctx"}

// efContextSites reads `context.Articles.Where(…)` in a file that does not
// declare the DbSet: the context class lives in its own file and handlers
// reach it through an injected parameter or field. The receiver must be a
// name the file types as a context (`ConduitContext context`, `TodoDbContext
// db`) or one of the conventional names; the DbSet property is staged by its
// name and bound to the table the context's own file declares for it. The
// chain may continue on following lines (`context\n.Articles\n.Where`).
// `context.Set<Article>()` names the entity; it is staged with the DbSet
// naming convention's table, the pluralised entity name. A file that
// imports EF Core (efCore) may use a conventional name with no context type
// in sight (a field declared in a partial class or a base class).
func efContextSites(src string, local map[string]bool, efCore bool) []ORMStatement {
	recv := map[string]bool{}
	for _, m := range efContext.FindAllStringSubmatch(src, -1) {
		recv[m[1]] = true
		recv["_"+m[1]] = true
	}
	if len(recv) == 0 && !efCore {
		return nil
	}
	for _, n := range efContextNames {
		if strings.Contains(src, n) {
			recv[n] = true
		}
	}
	var out []ORMStatement
	for i := 0; i < len(src); i++ {
		if !isWordByte(src[i]) || (i > 0 && (isWordByte(src[i-1]) || src[i-1] == '.')) {
			continue
		}
		j := i
		for j < len(src) && isWordByte(src[j]) {
			j++
		}
		name := src[i:j]
		i = j - 1
		if !recv[name] {
			continue
		}
		k := skipSpace(src, j)
		if k >= len(src) || src[k] != '.' {
			continue
		}
		k = skipSpace(src, k+1)
		p := k
		for p < len(src) && isWordByte(src[p]) {
			p++
		}
		prop := src[k:p]
		if prop == "" {
			continue
		}
		rest := src[p:]
		if end := strings.IndexAny(rest, ";{"); end >= 0 {
			rest = rest[:end]
		}
		if len(rest) > 600 {
			rest = rest[:600]
		}
		line := 1 + strings.Count(src[:k], "\n")
		lineStart := strings.LastIndexByte(src[:i+1], '\n') + 1
		if ormCommentLine(strings.TrimSpace(src[lineStart : i+1])) {
			continue
		}
		table := ""
		if prop == "Set" {
			m := efSetOf.FindStringSubmatchIndex(src[k-1:])
			if m == nil || m[0] != 0 {
				continue
			}
			table = EntityRef(ormFallback+pluralise(snakeCase(src[k-1+m[2]:k-1+m[3]])), src[k-1+m[2]:k-1+m[3]]+"s")
			rest = src[k-1+m[1]:]
			if end := strings.IndexAny(rest, ";{"); end >= 0 {
				rest = rest[:end]
			}
		} else {
			if !isTypeName(prop) || local[prop] {
				continue
			}
			table = EntityRef(ormGuess, prop)
		}
		method, access := ormClassifyStrict(strings.ReplaceAll(rest, "\n", " "), efMethods)
		if access == "" {
			continue
		}
		if st, ok := emit("efcore", "efcore."+method, access, line, true, table); ok {
			out = append(out, st)
		}
	}
	return out
}

func skipSpace(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	return i
}
