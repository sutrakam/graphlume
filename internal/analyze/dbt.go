package analyze

import (
	"path"
	"regexp"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze/db"
)

// dbt. A model is a SELECT in a .sql file with Jinja in it: `{{ ref('x') }}`
// names another model or a seed, `{{ source('s', 't') }}` a table loaded by
// something else. Read as plain SQL the file gave nothing true: the Jinja
// braces broke the statement, every CTE name was reported as a table, and a
// word of a `{# comment #}` that followed "from" was one too.
//
// What a model file states, all of it literal:
//
//   - a file under a models/ directory declares a table named after the file;
//   - each ref and source is a read of the named model, seed or table, by
//     that model;
//   - a table the SQL names directly, with the Jinja removed and the CTE
//     names left out, is a read as well.
//
// A seed (seeds/<name>.csv) declares the table dbt loads from it.

var (
	dbtRef    = regexp.MustCompile(`\{\{-?\s*ref\(\s*(?:['"][\w.-]+['"]\s*,\s*)?['"]([\w.-]+)['"]\s*(?:,[^)]*)?\)\s*-?\}\}`)
	dbtSource = regexp.MustCompile(`\{\{-?\s*source\(\s*['"][\w.-]+['"]\s*,\s*['"]([\w.-]+)['"]\s*\)\s*-?\}\}`)
	dbtMarker = regexp.MustCompile(`\{\{-?\s*(?:ref|source|config)\s*\(`)
	dbtBlock  = regexp.MustCompile(`(?s)\{#.*?#\}|\{%.*?%\}|\{\{.*?\}\}`)
	dbtConfig = regexp.MustCompile(`^\{\{-?\s*config\s*\(`)
	dbtCTE    = regexp.MustCompile(`(?i)(?:\bwith|,)\s+(?:recursive\s+)?(\w+)\s*(?:\([^)]*\)\s*)?as\s*(?:not\s+materialized\s*|materialized\s*)?\(`)
)

// dbtPlaceholder stands where a Jinja expression was, so `from {{ x }}` stays
// a statement that parses; it is never reported.
const dbtPlaceholder = "dbt_jinja_expr"

// isDBTSQL reports whether a .sql file is a dbt model, snapshot, analysis or
// test: it calls one of dbt's own Jinja functions.
func isDBTSQL(src string) bool { return dbtMarker.MatchString(src) }

// dbtModelName is the model a file under a models/ directory declares, or "".
func dbtModelName(p string) string {
	slash := "/" + strings.ToLower(path.Clean(strings.ReplaceAll(p, `\`, "/")))
	if !strings.Contains(slash, "/models/") || !strings.HasSuffix(slash, ".sql") {
		return ""
	}
	base := path.Base(slash)
	return strings.TrimSuffix(base, ".sql")
}

// dbtSeedName is the table a seed file declares, or "".
func dbtSeedName(p string) string {
	slash := "/" + strings.ToLower(path.Clean(strings.ReplaceAll(p, `\`, "/")))
	if !strings.HasSuffix(slash, ".csv") || !strings.Contains(slash, "/seeds/") {
		return ""
	}
	name := strings.TrimSuffix(path.Base(slash), ".csv")
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c != '_' && (c < '0' || c > '9') && (c < 'a' || c > 'z') {
			return ""
		}
	}
	return name
}

func dbtStatements(p, src string) []located {
	model := dbtModelName(p)
	var out []located
	add := func(verb string, access db.Access, table string, line int, existing bool) {
		st := db.Statement{Verb: verb, Access: access, Tables: []string{strings.ToLower(table)}, Certain: true, Existing: existing}
		out = append(out, located{Statement: st, Line: line, Framework: "dbt", Owner: model})
	}
	if model != "" {
		add("dbt.model", db.AccessDDL, model, 1, false)
	}
	lineOf := func(off int) int { return 1 + strings.Count(src[:off], "\n") }
	// A Jinja comment can hold a ref that is not in force.
	live := blankKeepLines(src, regexp.MustCompile(`(?s)\{#.*?#\}`))
	seen := map[string]bool{}
	for _, re := range []struct {
		re   *regexp.Regexp
		verb string
	}{{dbtRef, "dbt.ref"}, {dbtSource, "dbt.source"}} {
		for _, ix := range re.re.FindAllStringSubmatchIndex(live, -1) {
			name := live[ix[2]:ix[3]]
			if k := strings.LastIndexByte(name, '.'); k >= 0 {
				name = name[k+1:]
			}
			line := lineOf(ix[0])
			key := re.verb + "|" + name + "|" + itoa(line)
			if seen[key] {
				continue
			}
			seen[key] = true
			add(re.verb, db.AccessRead, name, line, false)
		}
	}

	// What is left is SQL. A table it names directly is read by the model;
	// its own CTEs are not tables.
	plain := dbtBlock.ReplaceAllStringFunc(src, func(m string) string {
		keep := strings.Repeat("\n", strings.Count(m, "\n"))
		if strings.HasPrefix(m, "{{") && !dbtConfig.MatchString(m) {
			return dbtPlaceholder + keep
		}
		return keep
	})
	ctes := map[string]bool{dbtPlaceholder: true}
	for _, m := range dbtCTE.FindAllStringSubmatch(plain, -1) {
		ctes[strings.ToLower(m[1])] = true
	}
	for _, st := range sqlFileStatements(plain) {
		var tables []string
		for _, t := range st.Tables {
			if !ctes[strings.ToLower(t)] {
				tables = append(tables, t)
			}
		}
		if len(tables) == 0 {
			continue
		}
		st.Tables = tables
		st.Owner = model
		out = append(out, st)
	}
	return out
}

// blankKeepLines replaces every match of re with its line breaks alone, so
// offsets after it still fall on the lines they did.
func blankKeepLines(src string, re *regexp.Regexp) string {
	return re.ReplaceAllStringFunc(src, func(m string) string {
		b := []byte(m)
		for i, c := range b {
			if c != '\n' {
				b[i] = ' '
			}
		}
		return string(b)
	})
}

// dbtSeedStatement declares the table a seed file loads.
func dbtSeedStatement(p string) []located {
	name := dbtSeedName(p)
	if name == "" {
		return nil
	}
	st := db.Statement{Verb: "dbt.seed", Access: db.AccessDDL, Tables: []string{name}, Certain: true}
	return []located{{Statement: st, Line: 1, Framework: "dbt"}}
}
