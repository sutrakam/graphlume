package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

var (
	ectoAliasGroup = relazy.New(`^alias\s+([\w.]+)\.\{([^}]*)\}`)
	ectoAliasOne   = relazy.New(`^alias\s+([\w.]+)(?:\s*,\s*as:\s*(\w+))?\s*$`)
	ectoRepoRead   = relazy.New(`\bRepo\.(all|one|get|get!|get_by|get_by!|exists\?|aggregate|preload|stream)\s*\(\s*([A-Z][\w.]*)?`)
	ectoRepoWrite  = relazy.New(`\bRepo\.(insert|insert!|update|update!|delete|delete!|insert_or_update|insert_or_update!)\s*\(`)
	ectoStruct     = relazy.New(`%([A-Z][\w.]*)\{|\b([A-Z][\w.]*)\.changeset\(`)
	ectoPipeHead   = relazy.New(`^([A-Z][\w.]*)\s*(?:\||$)`)
	ectoDef        = relazy.New(`^\s*defp?\s`)
)

// ectoAliases reads `alias A.B.{C, D}`, `alias A.B.C` and `alias A.B.C, as: E`
// into local name -> full module name.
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

// ectoCrossFile reads Repo calls and queries over a schema module declared in
// another file: `Repo.all(from(c in Comment, ...))`, `Repo.get_by!(Article,
// ...)`, `Article |> Repo.get_by(...)`, and `%Comment{} |> Comment.changeset(x)
// |> Repo.insert()`. The module is staged by its full name, through the
// file's aliases. local holds the schemas this file declares, by last name.
func ectoCrossFile(lines []string, local map[string]string) []ORMStatement {
	aliases := ectoAliases(lines)
	ref := func(mod string) (string, bool) {
		short := mod[strings.LastIndex(mod, ".")+1:]
		if mod == "Repo" || strings.HasPrefix(mod, "Ecto") || local[short] != "" {
			return "", false
		}
		if full, ok := aliases[mod]; ok {
			mod = full
		}
		return model.EntityRef("", mod), true
	}
	// head is the module a pipeline ending on line i starts from, or "".
	head := func(i int) string {
		for j := i; j >= 0 && j >= i-6; j-- {
			t := strings.TrimSpace(lines[j])
			if j < i && !strings.HasPrefix(strings.TrimSpace(lines[j+1]), "|>") {
				break
			}
			if m := ectoPipeHead.FindStringSubmatch(t); m != nil && !strings.HasPrefix(t, "|>") {
				return m[1]
			}
		}
		return ""
	}
	var out []ORMStatement
	add := func(verb string, access Access, line int, mod string) {
		if mod == "" {
			return
		}
		if table, ok := ref(mod); ok {
			if st, ok := emit("ecto", verb, access, line, true, table); ok {
				out = append(out, st)
			}
		}
	}
	for i, l := range lines {
		if ormCommentLine(strings.TrimSpace(l)) || strings.HasPrefix(strings.TrimSpace(l), "#") {
			continue
		}
		for _, m := range ectoFromMod.FindAllStringSubmatch(l, -1) {
			add("ecto.from", AccessRead, i+1, m[1])
		}
		for _, m := range ectoRepoRead.FindAllStringSubmatch(l, -1) {
			mod := m[2]
			if mod == "" && strings.Contains(l, "|>") {
				mod = head(i)
			}
			if mod == "Repo" || strings.HasPrefix(l[strings.Index(l, "Repo."):], "Repo."+m[1]+"(from") {
				continue // the from(...) inside is read above
			}
			add("ecto."+strings.TrimRight(m[1], "!?"), AccessRead, i+1, mod)
		}
		if m := ectoRepoWrite.FindStringSubmatch(l); m != nil {
			// The schema is the struct or changeset the statement was built
			// from, in this line or the pipeline above it.
			mod := ""
			for j := i; j >= 0 && j >= i-4 && mod == ""; j-- {
				if j < i && ectoDef.MatchString(lines[j]) {
					break
				}
				if s := ectoStruct.FindStringSubmatch(lines[j]); s != nil {
					mod = s[1] + s[2]
				}
			}
			add("ecto."+strings.TrimRight(m[1], "!"), AccessWrite, i+1, mod)
		}
	}
	return out
}
