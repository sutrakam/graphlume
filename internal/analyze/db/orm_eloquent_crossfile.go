package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Models queried from a file other than the one that declares them, for the
// ORMs whose reader looked only at the declaring file: Eloquent, Doctrine, EF
// Core, Ecto and ActiveRecord. Each use is staged as a reference to the model
// (model.EntityRef) for the whole-run pass (internal/registry) to bind to the
// table the model's own file declares. Where an import names the model (a
// PHP `use`, an Elixir `alias`) the reference carries it; where the language
// has none (Rails constants, EF Core DbSet properties) the reference is a
// speculative one, kept only if it names a model the repository declares.

var (
	phpNamespace  = relazy.New(`(?m)^\s*namespace\s+([\w\\]+)\s*;`)
	phpUse        = relazy.New(`(?m)^\s*use\s+\\?([\w\\]+)\\(\w+)(?:\s+as\s+(\w+))?\s*;`)
	phpStatic     = relazy.New(`\b([A-Z]\w*)\s*::\s*\w+`)
	phpClassConst = relazy.New(`\b(\w+)::class\b`)
)

// phpImports reads `use App\Models\Tag;` (and `as` aliases) into local name ->
// (namespace with a trailing backslash, class), keeping only classes of the
// file's own root namespace: the application's models, never a framework
// facade such as `Illuminate\Support\Facades\Route`.
func phpImports(src string) map[string]pyImport {
	root := ""
	if m := phpNamespace.FindStringSubmatch(src); m != nil {
		root = strings.SplitN(m[1], `\`, 2)[0]
	}
	out := map[string]pyImport{}
	if root == "" {
		return out
	}
	for _, m := range phpUse.FindAllStringSubmatch(src, -1) {
		if strings.SplitN(m[1], `\`, 2)[0] != root {
			continue
		}
		local := m[2]
		if m[3] != "" {
			local = m[3]
		}
		out[local] = pyImport{module: m[1] + `\`, name: m[2]}
	}
	return out
}

// eloquentImportedSites reads `Tag::all()`, `Article::where(...)` on a model
// class this file imports.
func eloquentImportedSites(src string, local map[string]bool) []ORMStatement {
	if !strings.Contains(src, "::") {
		return nil
	}
	imports := phpImports(src)
	used := map[string]bool{}
	for _, m := range phpStatic.FindAllStringSubmatch(src, -1) {
		used[m[1]] = true
	}
	var ents []ormEntity
	for name, imp := range imports {
		if local[name] || !used[name] {
			continue
		}
		ents = append(ents, ormEntity{receiver: name, table: EntityRef(imp.module, imp.name), certain: true})
	}
	if len(ents) == 0 {
		return nil
	}
	// `Post::class` names the class and calls nothing: masked, so the rest
	// of its line (`getRepository(Post::class)->find(1)`) is not read as a
	// query on the model.
	return ormSites("eloquent", strings.Split(phpClassConst.ReplaceAllString(src, "$1  class"), "\n"), ents, eloquentMethods)
}
