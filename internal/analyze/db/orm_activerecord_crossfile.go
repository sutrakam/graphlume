package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// railsConstant is a capitalised Ruby constant followed by a method call.
var (
	railsConstant  = relazy.New(`\b([A-Z][A-Za-z0-9]*)\s*\.\s*[a-z_]\w*`)
	railsDynFinder = relazy.New(`\.\s*find_(?:all_)?by_\w+[!?]?`)
)

// railsConstantSites reads `Article.find_by_slug!(...)`, `User.where(...)` in
// a Ruby file under app/ or lib/ that is not the model's own. A Rails model
// is a global constant with no import, so the use is staged by name
// (EntityModuleRails) and kept only when a model of that name is declared
// under app/models.
func railsConstantSites(path, src string, local map[string]bool) []ORMStatement {
	p := "/" + strings.ToLower(strings.ReplaceAll(path, `\`, "/"))
	if !strings.Contains(p, "/app/") && !strings.Contains(p, "/lib/") {
		return nil
	}
	seen := map[string]bool{}
	var ents []ormEntity
	for _, m := range railsConstant.FindAllStringSubmatch(src, -1) {
		if local[m[1]] || seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		ents = append(ents, ormEntity{receiver: m[1], table: model.EntityRef(model.EntityModuleRails, m[1]), certain: true})
	}
	if len(ents) == 0 {
		return nil
	}
	// A dynamic finder (`find_by_slug!`) is a read, as find_by is.
	lines := strings.Split(railsDynFinder.ReplaceAllStringFunc(src, func(f string) string {
		return ".find_by" + strings.Repeat(" ", len(f)-len(".find_by"))
	}), "\n")
	return ormSites("activerecord", lines, ents, arMethods)
}
