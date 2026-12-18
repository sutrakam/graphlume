package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Ecto. `schema "users" do` states the table of the enclosing module, so a
// declaration is always certain. A query names its source in `from(u in
// "users")` — a literal table — or `from(u in User)` for a schema the same
// file declares; `Repo.insert_all("t", ..)`, `update_all` and `delete_all`
// accept a literal table too. A source held in a variable is not reported.

var (
	ectoModule    = relazy.New(`^defmodule\s+([\w.]+)\s+do\b`)
	ectoSchema    = relazy.New(`^schema\s+"([^"]+)"\s*(?:,|do\b)`)
	ectoFromLit   = relazy.New(`\bfrom\s*\(?\s*\w+\s+in\s+"([^"]+)"`)
	ectoFromMod   = relazy.New(`\bfrom\s*\(?\s*\w+\s+in\s+([A-Z][\w.]*)`)
	ectoRepoAlias = relazy.New(`(?m)^\s*alias\s+[\w.]+\.Repo\s*$`)
	ectoBulk      = relazy.New(`\.\s*(insert_all|update_all|delete_all)\s*\(\s*"([^"]+)"`)
)

func ectoStatements(src string) []ORMStatement {
	if !ormGated(src, "use Ecto.Schema", "import Ecto.Query", "Ecto.Repo") {
		// A context that queries schemas declared elsewhere through its
		// application's Repo (`alias MyApp.Repo`) imports nothing of Ecto.
		if !ectoRepoAlias.MatchString(src) {
			return nil
		}
		return ectoCrossFile(strings.Split(src, "\n"), nil)
	}
	lines := strings.Split(src, "\n")
	schemas := map[string]string{}
	module := ""
	var out []ORMStatement
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if m := ectoModule.FindStringSubmatch(t); m != nil {
			module = m[1]
		}
		if m := ectoSchema.FindStringSubmatch(t); m != nil {
			if module != "" {
				schemas[module[strings.LastIndex(module, ".")+1:]] = m[1]
			}
			if st, ok := emit("ecto", "ecto.schema", AccessDDL, i+1, true, m[1]); ok {
				out = append(out, st)
			}
		}
	}
	for i, l := range lines {
		if ormCommentLine(strings.TrimSpace(l)) {
			continue
		}
		for _, m := range ectoFromLit.FindAllStringSubmatch(l, -1) {
			if st, ok := emit("ecto", "ecto.from", AccessRead, i+1, true, m[1]); ok {
				out = append(out, st)
			}
		}
		for _, m := range ectoFromMod.FindAllStringSubmatch(l, -1) {
			table, ok := schemas[m[1][strings.LastIndex(m[1], ".")+1:]]
			if !ok {
				continue
			}
			if st, ok := emit("ecto", "ecto.from", AccessRead, i+1, true, table); ok {
				out = append(out, st)
			}
		}
		for _, m := range ectoBulk.FindAllStringSubmatch(l, -1) {
			if st, ok := emit("ecto", "ecto."+m[1], AccessWrite, i+1, true, m[2]); ok {
				out = append(out, st)
			}
		}
	}
	return append(out, ectoCrossFile(lines, schemas)...)
}
