package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Eloquent. `protected $table = 'x'` states the table; otherwise Laravel
// pluralises the snake_cased class name, which is overridable and so never
// certain.

var (
	eloquentClass = relazy.New(`^(?:final\s+|abstract\s+)?class\s+(\w+)\s+extends\s+(?:Model|Authenticatable|Pivot)\b`)
	eloquentTable = relazy.New(`\$table\s*=\s*["']([^"']+)["']`)
	phpClassLine  = relazy.New(`^(?:final\s+|abstract\s+)?class\s+\w+`)
)

var eloquentMethods = ormMethods{
	read: methodSet("where", "find", "findOrFail", "all", "get", "first", "firstOrFail", "count", "pluck", "exists",
		"with", "orderBy", "latest", "paginate", "whereIn", "sum", "max", "min", "avg"),
	write: methodSet("create", "update", "delete", "destroy", "insert", "forceDelete", "truncate", "increment", "decrement", "save"),
	both:  methodSet("updateOrCreate", "firstOrCreate"),
}

// phpNotModels are Laravel's facades and helpers: `Schema::create`,
// `Route::get` and `Cache::get` are static calls with a query method's name
// on a class that is never a model.
var phpNotModels = methodSet("Schema", "DB", "Route", "Cache", "Auth", "Session", "Storage", "Log", "Config",
	"Event", "Mail", "Queue", "Validator", "Hash", "Gate", "View", "Redirect", "Response", "Request", "Cookie",
	"Artisan", "Bus", "File", "Http", "Lang", "Notification", "Password", "Redis", "URL", "Str", "Arr", "Carbon",
	"App", "Blade", "Broadcast", "Crypt", "Date", "Input", "RateLimiter", "Collection", "Factory", "JWTAuth")

func eloquentStatements(src string) []ORMStatement {
	lines := strings.Split(src, "\n")
	if !strings.Contains(src, `Illuminate\Database\Eloquent`) {
		// No model is declared here: `Tag::all()` in a controller is staged
		// by the class's name.
		return ormGuessSites("eloquent", lines, phpNotModels, "::", eloquentMethods)
	}
	var ents []ormEntity
	for i, l := range lines {
		m := eloquentClass.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		e := ormEntity{receiver: m[1], line: i + 1, table: pluralise(snakeCase(m[1])), verb: "eloquent.model"}
		for _, b := range ormBody(lines, i, phpClassLine) {
			if t := eloquentTable.FindStringSubmatch(b); t != nil {
				e.table, e.certain = t[1], true
			}
		}
		ents = append(ents, e)
	}
	local := map[string]bool{}
	for name := range phpNotModels {
		local[name] = true
	}
	for _, e := range ents {
		local[e.receiver] = true
	}
	out := append(ormDeclarations("eloquent", ents), ormSites("eloquent", lines, ents, eloquentMethods)...)
	return append(out, ormGuessSites("eloquent", lines, local, "::", eloquentMethods)...)
}
