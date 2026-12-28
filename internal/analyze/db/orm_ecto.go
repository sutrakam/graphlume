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
	ectoModule  = relazy.New(`^defmodule\s+([\w.]+)\s+do\b`)
	ectoSchema  = relazy.New(`^schema\s+"([^"]+)"\s*(?:,|do\b)`)
	ectoFromLit = relazy.New(`\bfrom\s*\(?\s*\w+\s+in\s+"([^"]+)"`)
	ectoFromMod = relazy.New(`\bfrom\s*\(?\s*\w+\s+in\s+([A-Z][\w.]*)`)
	ectoBulk    = relazy.New(`\.\s*(insert_all|update_all|delete_all)\s*\(\s*"([^"]+)"`)
)

// Repo calls that name a schema module as their first argument, and what a
// changeset or struct piped into Repo does.
var (
	ectoRepoRead  = relazy.New(`\bRepo\.(get!?|get_by!?|all|one!?|exists\?|aggregate|stream|preload|reload!?)\(\s*([A-Z][\w.]*)\s*[,)]`)
	ectoRepoBulk  = relazy.New(`\bRepo\.(insert_all|update_all|delete_all)\(\s*([A-Z][\w.]*)\s*[,)]`)
	ectoPipeRead  = relazy.New(`\|>\s*Repo\.(get!?|get_by!?|all|one!?|exists\?|aggregate|stream)\b`)
	ectoPipeWrite = relazy.New(`\bRepo\.(insert!?|update!?|delete!?|insert_or_update!?)\b`)
	ectoPipeHead  = relazy.New(`(?:^|[\s(=])([A-Z][\w.]*)\s*(?:\|>|$)`)
	ectoStruct    = relazy.New(`%([A-Z][\w.]*)\{`)
	ectoChangeset = relazy.New(`\b([A-Z][\w.]*)\.\w*changeset\(`)
	ectoDefLine   = relazy.New(`^\s*defp?\s`)
)

// ectoModuleRef stages a schema module by its full name, through the file's
// aliases (`alias RealWorld.Blog.{Article, Comment}`): the registry matches
// it by its last segment, and by the full name where two schemas share one.
func ectoModuleRef(mod string, aliases map[string]string) string {
	if full, ok := aliases[mod]; ok {
		mod = full
	} else if i := strings.IndexByte(mod, '.'); i > 0 {
		// `Blog.Comment` through `alias RealWorld.Blog`.
		if full, ok := aliases[mod[:i]]; ok {
			mod = full + mod[i:]
		}
	}
	return EntityRef(ormGuess, mod)
}

func ectoStatements(src string) []ORMStatement {
	if !ormGated(src, "use Ecto.Schema", "import Ecto.Query", "Ecto.Repo", "Ecto.Changeset", "Ecto.Multi") {
		return nil
	}
	lines := strings.Split(src, "\n")
	aliases := ectoAliases(lines)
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
				// A schema module declared in its own file, queried from a
				// context module: staged by the module's name.
				table = ectoModuleRef(m[1], aliases)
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
		table := func(mod string) string {
			if t, ok := schemas[mod[strings.LastIndex(mod, ".")+1:]]; ok {
				return t
			}
			return ectoModuleRef(mod, aliases)
		}
		for _, re := range []*relazy.Regexp{ectoJoin, ectoJoinPipe} {
			for _, m := range re.FindAllStringSubmatch(l, -1) {
				target := m[2]
				if target == "" {
					target = table(m[3])
				}
				if st, ok := emit("ecto", "ecto."+m[1], AccessRead, i+1, true, target); ok {
					out = append(out, st)
				}
			}
		}
		for _, m := range ectoRepoRead.FindAllStringSubmatch(l, -1) {
			if st, ok := emit("ecto", "ecto."+strings.TrimRight(m[1], "!?"), AccessRead, i+1, true, table(m[2])); ok {
				out = append(out, st)
			}
		}
		for _, m := range ectoRepoBulk.FindAllStringSubmatch(l, -1) {
			if st, ok := emit("ecto", "ecto."+m[1], AccessWrite, i+1, true, table(m[2])); ok {
				out = append(out, st)
			}
		}
		// `Article |> Repo.get_by(slug: s)` and the pipeline form, where the
		// schema module heads the pipe a few lines above the Repo call.
		if m := ectoPipeRead.FindStringSubmatch(l); m != nil {
			if mod := ectoPipeSubject(lines, i, ectoPipeHead); mod != "" {
				if st, ok := emit("ecto", "ecto."+strings.TrimRight(m[1], "!?"), AccessRead, i+1, true, table(mod)); ok {
					out = append(out, st)
				}
			}
		}
		// `%Comment{} |> Comment.changeset(attrs) |> Repo.insert()`: the
		// struct or the changeset module names what is written.
		if m := ectoPipeWrite.FindStringSubmatch(l); m != nil {
			mod := ectoPipeSubject(lines, i, ectoChangeset)
			if mod == "" {
				mod = ectoPipeSubject(lines, i, ectoStruct)
			}
			if mod != "" {
				if st, ok := emit("ecto", "ecto."+strings.TrimRight(m[1], "!?"), AccessWrite, i+1, true, table(mod)); ok {
					out = append(out, st)
				}
			}
		}
	}
	return out
}

// ectoPipeSubject finds the module a pipeline ending at line i starts from:
// the nearest match of re on that line or the lines above it, back to the
// start of the pipeline (a line that does not begin with `|>`), and no
// further than the enclosing function's `def`.
func ectoPipeSubject(lines []string, i int, re *relazy.Regexp) string {
	for j := i; j >= 0 && j >= i-8; j-- {
		l := lines[j]
		if ms := re.FindAllStringSubmatch(l, -1); len(ms) > 0 {
			name := ms[len(ms)-1][1]
			if name != "Repo" && !strings.HasPrefix(name, "Ecto") && !strings.HasSuffix(name, "Repo") {
				return name
			}
		}
		if ectoDefLine.MatchString(l) || !strings.HasPrefix(strings.TrimSpace(l), "|>") {
			break
		}
	}
	return ""
}
