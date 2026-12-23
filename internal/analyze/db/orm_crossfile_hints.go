package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// What a file says about where a model it names by class comes from.
//
// A use known only by its class name is staged as EntityRef(ormGuess, Class)
// and bound by name within its ORM (orm_registry.go). Where the file says
// more, the reference carries it: a PHP `use` gives the class's namespace
// (staged as the module "?<namespace>", still a guess, so a class no file
// declares is not reported) and its real name under an alias (`use
// App\Models\Article as Post`); an Elixir alias gives the schema's full
// module name. The registry prefers the declaration the hint points at and
// falls back to the name alone when it points at none.

var (
	phpUse         = relazy.New(`(?m)^\s*use\s+\\?([A-Za-z_][\w\\]*)\\(\w+)(?:\s+as\s+(\w+))?\s*;`)
	ectoAliasGroup = relazy.New(`^alias\s+([\w.]+)\.\{([^}]*)\}`)
	ectoAliasOne   = relazy.New(`^alias\s+([\w.]+)(?:\s*,\s*as:\s*(\w+))?\s*$`)
)

// phpUses maps each class name a PHP file's `use` statements bring into
// scope, lower-cased as staged, to its namespace (`app\models\`) and its own
// name.
func phpUses(src string) map[string][2]string {
	out := map[string][2]string{}
	for _, m := range phpUse.FindAllStringSubmatch(src, -1) {
		local := m[2]
		if m[3] != "" {
			local = m[3]
		}
		out[strings.ToLower(local)] = [2]string{strings.ToLower(m[1]) + `\`, strings.ToLower(m[2])}
	}
	return out
}

// qualifyPHPRefs rewrites the guessed model references of a PHP file through
// its `use` statements: the alias to the class's own name, and the namespace
// as the reference's hint.
func qualifyPHPRefs(out []ORMStatement, src string) []ORMStatement {
	uses := phpUses(src)
	if len(uses) == 0 {
		return out
	}
	for i := range out {
		for j, t := range out[i].Tables {
			mod, class, ok := model.ParseEntityRef(t)
			if !ok || mod != ormGuess {
				continue
			}
			if u, ok := uses[class]; ok {
				out[i].Tables[j] = EntityRef(ormGuess+u[0], u[1])
			}
		}
	}
	return out
}

// ectoAliases reads `alias A.B.{C, D}`, `alias A.B.C` and `alias A.B.C, as:
// E` into local name -> full module name.
func ectoAliases(lines []string) map[string]string {
	out := map[string]string{}
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if m := ectoAliasGroup.FindStringSubmatch(t); m != nil {
			for _, n := range strings.Split(m[2], ",") {
				if n = strings.TrimSpace(n); n != "" {
					out[n] = m[1] + "." + n
				}
			}
			continue
		}
		if m := ectoAliasOne.FindStringSubmatch(t); m != nil {
			local := m[1][strings.LastIndex(m[1], ".")+1:]
			if m[2] != "" {
				local = m[2]
			}
			out[local] = m[1]
		}
	}
	return out
}

// railsAppFile reports whether a Ruby file is application code a Rails
// model constant is used from: under app/ or lib/. A seed, a spec or a
// script is not read for guessed model uses.
func railsAppFile(path string) bool {
	p := "/" + strings.ToLower(strings.ReplaceAll(path, `\`, "/"))
	return strings.Contains(p, "/app/") || strings.Contains(p, "/lib/")
}
