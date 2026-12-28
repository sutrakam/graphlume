package registry

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// The repository-wide entity registry: every ORM model the run declares, by
// the name other files spell it with, and the table it maps to.
//
// A model is declared in one file and queried from many. Each extractor
// (internal/analyze/db) stages the declaration on the model's own line and
// stages a use in another file as a reference to the model
// (model.EntityRef); bindTableAccesses resolves the reference here. Nothing
// is stored for the registry itself: it is read from the staged declarations
// and the symbols that hold them, so an existing index needs no migration.

// ormDeclFamilies names, for each declaration verb an extractor stages, the
// ORM it belongs to. A use binds only to a declaration of its own ORM: an
// ActiveRecord `User.find` is not answered by a JPA entity called User.
var ormDeclFamilies = map[string]string{
	"sqlalchemy.__tablename__": "sqlalchemy",
	"sqlmodel.model":           "sqlalchemy",
	"django.model":             "django",
	"typeorm.entity":           "typeorm",
	"room.Entity":              "room",
	"activerecord.model":       "activerecord",
	"eloquent.model":           "eloquent",
	"doctrine.entity":          "doctrine",
	"ecto.schema":              "ecto",
	"exposed.table":            "exposed",
	"efcore.DbSet":             "efcore",
	"jpa.@Entity":              "jpa",
	"gorm.TableName":           "gorm",
	"gorm.TableName()":         "gorm",
}

// ormFamily is the ORM a staged verb belongs to ("" for raw SQL).
func ormFamily(verb string) string {
	i := strings.IndexByte(verb, '.')
	if i <= 0 {
		return ""
	}
	switch f := verb[:i]; f {
	case "sqlmodel":
		return "sqlalchemy"
	default:
		return f
	}
}

// ormModelDecl is one declaration of a model: the file, the table, the ORM,
// and whether the source states the table's name (certain) or the ORM's
// naming convention supplied it.
type ormModelDecl struct {
	path, table string
	family      string
	certain     bool
	// qual is the model's full name as its symbol states it, lower-cased
	// (`realworld.blog.comment` for an Elixir schema module).
	qual string
}

// ormModelIndex maps a lowercased model name to every declaration of it.
type ormModelIndex map[string][]ormModelDecl

// ormSimpleName is the last segment of a qualified name: `Blog::Article`,
// `RealWorld.Blog.Comment` and `App\Tag` are spelled `Article`, `Comment`
// and `Tag` where they are used.
func ormSimpleName(name string) string {
	if i := strings.LastIndexAny(name, ".:\\"); i >= 0 {
		name = name[i+1:]
	}
	return strings.ToLower(name)
}

// ormModels reads the run's ORM model declarations: each declaration
// statement an extractor staged, joined to the symbol that names the model
// at that line. That is the class (or module, or object) whose lines hold
// the statement; for EF Core it is the DbSet property on the statement's own
// line, since `context.Articles` is how a query spells the set, and for
// Exposed the table object on that line. A Spring
// Data repository interface is registered under its own name with its
// entity's table, so `owners.save(o)` on an injected OwnerRepository
// resolves in a file that names neither the entity nor the table.
func (r *Registry) ormModels(ctx context.Context, runID int64) (ormModelIndex, inheritedTables, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT ta.verb, s.kind, CASE s.kind WHEN 'method' THEN s.fqn ELSE s.name END, f.path, lower(ta.table_name), ta.certain,
		       s.start_line, ta.start_line
		  FROM table_accesses ta
		  JOIN files f ON f.id = ta.file_id
		  JOIN symbols s ON s.file_id = ta.file_id AND s.index_run_id = ta.index_run_id
		       AND ta.start_line BETWEEN s.start_line AND s.end_line
		       AND s.kind IN ('class','interface','struct','object','package','module','namespace','record','trait','field','property','variable','constant','method')
		 WHERE ta.index_run_id = ?
		   AND (ta.access = 'DDL' OR ta.verb GLOB 'jpa.*Repository')
		   AND ta.verb GLOB '*.*'
		 ORDER BY f.path, ta.start_line, s.start_line DESC, s.id`, runID)
	if err != nil {
		return nil, nil, fmt.Errorf("registry: read ORM models: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := ormModelIndex{}
	seen := map[string]bool{}
	type repo struct{ name, path, table string }
	var repos []repo
	// Models on a base of another file, settled once every other is known.
	var pending []inheritDecl
	for rows.Next() {
		var verb, kind, name, p, table string
		var certain, symLine, line int
		if err := rows.Scan(&verb, &kind, &name, &p, &table, &certain, &symLine, &line); err != nil {
			return nil, nil, err
		}
		family, isDecl := ormDeclFamilies[verb]
		isRepo := !isDecl && strings.HasPrefix(verb, "jpa.") && strings.HasSuffix(verb, "Repository")
		if !isDecl && !isRepo {
			continue
		}
		member := kind == "field" || kind == "property" || kind == "variable" || kind == "constant"
		switch {
		case verb == "efcore.DbSet":
			if !member || symLine != line {
				continue
			}
		case verb == "exposed.table":
			// A Kotlin `object Wishlists : Table()` is the declaration's own
			// line, whatever kind the grammar gives an object.
			if symLine != line {
				continue
			}
		case isRepo:
			if kind != "interface" && kind != "class" {
				continue
			}
		case family == "gorm":
			// The statement is the TableName method; its receiver is the
			// model: `models/company.go:Company.TableName`.
			if kind != "method" {
				continue
			}
			recv, ok := strings.CutSuffix(name, ".TableName")
			if !ok {
				continue
			}
			name = recv
		case member || kind == "method":
			continue
		}
		// One declaration per (file, table, line): the innermost symbol
		// containing the line came first (start_line DESC).
		key := fmt.Sprintf("%s\x00%s\x00%d", p, table, line)
		if seen[key] {
			continue
		}
		seen[key] = true
		if ref, ok := model.ParseInheritRef(table); ok {
			pending = append(pending, inheritDecl{path: p, family: family, name: name, ref: table, parsed: ref})
			continue
		}
		if isRepo {
			repos = append(repos, repo{name: name, path: p, table: table})
			continue
		}
		k := ormSimpleName(name)
		out[k] = append(out[k], ormModelDecl{path: p, table: table, family: family, certain: certain != 0, qual: strings.ToLower(name)})
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	// Repositories last: a repository's table may itself be a reference to
	// an entity declared in another file.
	for _, rp := range repos {
		table, certain := rp.table, true
		if mod, class, isRef := model.ParseEntityRef(rp.table); isRef {
			resolved, _, weak := out.resolve(mod, class, rp.path, "jpa")
			if resolved == "" {
				continue
			}
			table, certain = resolved, !weak
		}
		k := ormSimpleName(rp.name)
		out[k] = append(out[k], ormModelDecl{path: rp.path, table: table, family: "jpa", certain: certain})
	}
	tables, err := r.resolveInherited(ctx, runID, out, pending)
	if err != nil {
		return nil, nil, err
	}
	return out, tables, nil
}

// Module markers an extractor writes in place of an import path.
const (
	// ormGuessModule marks a use whose receiver is only a capitalised name
	// followed by a query method (`Tag.where`, `Tag::all()`): the language
	// has no import that says where the class lives, so the name is all
	// there is, and a name no model declares is not reported at all.
	ormGuessModule = "?"
	// A guess may carry a hint after the marker: `?app\models\` is a PHP
	// class whose `use` states its namespace. The hint picks among the
	// declarations of that name; one it matches none of is still bound by
	// name, and a name no model declares is still not reported.
	// ormFallbackPrefix precedes the table the ORM's naming convention
	// gives a type the source states is an entity (`JpaRepository<OrderItem,
	// Long>`), used when no file here declares that entity.
	ormFallbackPrefix = "~"
)

// resolve finds the table the model class names, for a use in the file at
// from. module is the import path the use's file states for the class, or
// one of the markers above. It returns "" when nothing here declares that
// class's table, or when the candidates disagree and nothing breaks the tie:
// an unbound access is a visible gap, a wrong table an invisible lie.
//
// The import path decides first (`app.domain.models` -> a file ending in
// app/domain/models.py, `./user.entity` relative to the importing file).
// Failing that — a model re-exported through a package, or a language whose
// classes are found by name — the declaring file nearest the using one in
// the tree wins.
//
// weak reports a binding that rests on a convention: the table's name was
// derived, not stated; or the class was matched by name although the file
// gave an import path that matched no declaration; or several classes share
// the name and the nearest was taken.
func (idx ormModelIndex) resolve(module, class, from, family string) (table, how string, weak bool) {
	fallback := ""
	if strings.HasPrefix(module, ormFallbackPrefix) {
		fallback, module = module[len(ormFallbackPrefix):], ""
	}
	hint := ""
	if strings.HasPrefix(module, ormGuessModule) {
		hint, module = module[len(ormGuessModule):], ""
	}
	named := module != ""
	var cands []ormModelDecl
	for _, c := range idx[ormSimpleName(class)] {
		if family == "" || c.family == family {
			cands = append(cands, c)
		}
	}
	if strings.ContainsAny(class, ".:\\") {
		// A qualified name (an Elixir alias's full module): the declaration
		// of that very module, when one is declared under that name.
		var same []ormModelDecl
		for _, c := range cands {
			if c.qual == strings.ToLower(class) {
				same = append(same, c)
			}
		}
		if len(same) > 0 {
			cands = same
		}
	}
	if family == "activerecord" && hint == "" && !named && railsApp(from) {
		// A constant in a Rails application autoloads from app/models; a
		// class of that name elsewhere (lib/, a script) is not that model.
		var models []ormModelDecl
		for _, c := range cands {
			if strings.Contains("/"+strings.ToLower(c.path), "/app/models/") {
				models = append(models, c)
			}
		}
		cands = models
	}
	if hint != "" {
		// A PHP namespace: PSR-4 puts the class in a file named after it
		// under the namespace's directory, below whatever directory the
		// root namespace maps to (`App\` -> app/ or src/). The namespace
		// spelled out as directories first (App\ -> app/), then below any
		// directory.
		for _, root := range []bool{true, false} {
			var byNS []ormModelDecl
			for _, c := range cands {
				if phpNamespaceFile(c.path, hint, class, root) {
					byNS = append(byNS, c)
				}
			}
			if len(byNS) > 0 {
				cands = byNS
				break
			}
		}
	}
	if len(cands) == 0 {
		if fallback != "" {
			return fallback, "naming convention for entity " + class, true
		}
		return "", "", false
	}
	pick := func(list []ormModelDecl) (ormModelDecl, bool) {
		// Nearest to the using file; a tie between different tables is
		// refused.
		best, bestTables := -1, map[string]ormModelDecl{}
		for _, c := range list {
			n := commonDirDepth(c.path, from)
			if n > best {
				best, bestTables = n, map[string]ormModelDecl{c.table: c}
			} else if n == best {
				if prev, ok := bestTables[c.table]; !ok || (c.certain && !prev.certain) {
					bestTables[c.table] = c
				}
			}
		}
		if len(bestTables) != 1 {
			return ormModelDecl{}, false
		}
		for _, c := range bestTables {
			return c, true
		}
		return ormModelDecl{}, false
	}
	if named {
		want := moduleFiles(module, from)
		var byImport []ormModelDecl
		for _, c := range cands {
			// The staged module was lower-cased with the table names it
			// travels with, so a path is matched without regard to case.
			p := strings.ToLower(c.path)
			for _, w := range want {
				if p == w || strings.HasSuffix(p, "/"+w) {
					byImport = append(byImport, c)
					break
				}
			}
		}
		if len(byImport) > 0 {
			c, ok := pick(byImport)
			if !ok {
				return "", "", false
			}
			return c.table, "ORM model " + class + " imported from " + module + conventionNote(c), !c.certain
		}
	}
	c, ok := pick(cands)
	if !ok {
		return "", "", false
	}
	tables := map[string]bool{}
	for _, x := range cands {
		tables[x.table] = true
	}
	// By name alone it is as sure as the declaration when the language has
	// no import path to check and one table answers to the name.
	weak = named || len(tables) > 1 || !c.certain
	return c.table, "ORM model by name: " + class + " declared in " + c.path + conventionNote(c), weak
}

// resolveGo finds the table a Go type's TableName method states. A Go type is
// named by its package, so the method counts only in that package: the using
// file's own directory when pkg is ".", else the directory whose import path
// is pkg. A type with no such method has none to give, and one the package
// states twice (two build-tagged files) under different names is refused.
func (idx ormModelIndex) resolveGo(pkg, class, from string, modules map[string]string) (table, how string) {
	for _, c := range idx[ormSimpleName(class)] {
		if c.family != "gorm" {
			continue
		}
		dir := path.Dir(c.path)
		if pkg == "." {
			if dir != path.Dir(from) {
				continue
			}
		} else if !strings.EqualFold(importPathOf(dir, modules), pkg) {
			continue
		}
		if table != "" && table != c.table {
			return "", ""
		}
		table, how = c.table, "GORM model "+class+", TableName in "+c.path
	}
	return table, how
}

// goModulePaths maps each directory holding an indexed go.mod to the module
// path it declares.
func (r *Registry) goModulePaths(ctx context.Context, runID int64) (map[string]string, error) {
	mods, err := r.GoModFiles(ctx, runID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(mods))
	for _, m := range mods {
		for _, l := range strings.Split(m.Content, "\n") {
			if f := strings.Fields(l); len(f) >= 2 && f[0] == "module" {
				out[path.Dir(m.Path)] = strings.Trim(f[1], `"`)
				break
			}
		}
	}
	return out, nil
}

func conventionNote(c ormModelDecl) string {
	if c.certain {
		return ""
	}
	return ", table name by the ORM's naming convention"
}

// packageImporters is the set of files that import one of the packages, by
// lower-cased path.
type packageImporters map[string]map[string]bool

func (r *Registry) packageImporters(ctx context.Context, runID int64, pkgs ...string) (packageImporters, error) {
	out := packageImporters{}
	for _, pkg := range pkgs {
		rows, err := r.db.QueryContext(ctx, `
			SELECT DISTINCT lower(f.path)
			  FROM file_imports i JOIN files f ON f.id = i.file_id
			 WHERE i.index_run_id = ? AND i.path = ?`, runID, pkg)
		if err != nil {
			return nil, fmt.Errorf("registry: read importers of %s: %w", pkg, err)
		}
		set := map[string]bool{}
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				_ = rows.Close()
				return nil, err
			}
			set[p] = true
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		out[pkg] = set
	}
	return out, nil
}

// imports reports whether the module a file at from imports as module is a
// file that itself imports pkg.
func (p packageImporters) imports(module, from, pkg string) bool {
	set := p[pkg]
	if len(set) == 0 {
		return false
	}
	for _, w := range moduleFiles(module, from) {
		if set[w] {
			return true
		}
		for f := range set {
			if strings.HasSuffix(f, "/"+w) {
				return true
			}
		}
	}
	return false
}

// railsApp reports whether a file sits in a Rails application's app/ tree.
func railsApp(from string) bool {
	return strings.Contains("/"+strings.ToLower(from), "/app/")
}

// phpNamespaceFile reports whether the file at p is where PSR-4 puts class
// in namespace ns (`app\models\`): app/Models/Article.php when root, else
// <any dir>/Models/Article.php, the root namespace's own directory being any
// (Symfony maps App\ to src/).
func phpNamespaceFile(p, ns, class string, root bool) bool {
	p = strings.ToLower(p)
	parts := strings.Split(strings.Trim(strings.ToLower(ns), `\`), `\`)
	if !root {
		parts = parts[1:]
	}
	want := strings.Join(append(parts, strings.ToLower(ormSimpleName(class))), "/") + ".php"
	return p == want || strings.HasSuffix(p, "/"+want)
}
