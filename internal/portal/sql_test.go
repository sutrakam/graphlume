package portal

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
)

// TestEverySQLStatementRunsOnARealIndex runs every SQL statement the portal's
// scripts hold against an index with the current schema, through the reader the
// graph tool uses. A statement that names a column the schema does not have
// fails here, not on the page. The scripts read rows by column name, so the
// names of a statement's columns must also differ from each other.
func TestEverySQLStatementRunsOnARealIndex(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "0000000000000000000000000000000000000000")
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	// The fewest statements each script is known to hold: a scan that stops
	// finding them must fail rather than pass with nothing checked.
	atLeast := map[string]int{"app.js": 7, "map.js": 24}
	for name, src := range scripts(t) {
		found := sqlStatements(t, src)
		if len(found) < atLeast[name] {
			t.Errorf("%s: found %d SQL statements, want at least %d", name, len(found), atLeast[name])
		}
		for _, st := range found {
			res, err := reg.QueryGraph(ctx, st.query, 200)
			if err != nil {
				t.Errorf("%s:%d: %v\n%s", name, st.line, err, st.query)
				continue
			}
			seen := map[string]bool{}
			for _, c := range res.Columns {
				if seen[c] {
					t.Errorf("%s:%d: two columns are named %q, and a row read by name keeps one of them\n%s", name, st.line, c, st.query)
				}
				seen[c] = true
			}
		}
	}
}

type sqlStatement struct {
	line  int
	query string
}

var (
	sqlStart  = regexp.MustCompile("[`\"'](\\s*)(SELECT|WITH)\\s")
	jsIdent   = regexp.MustCompile(`^[A-Za-z_$][\w$]*$`)
	jsCall    = regexp.MustCompile(`^([A-Za-z_$][\w$]*)\(`)
	jsColumn  = regexp.MustCompile(`^'([\w.]+)'`)
	jsSpace   = regexp.MustCompile(`\s+`)
	jsNumeric = regexp.MustCompile(`^(\+.*|\d+|S\.depth|maxHops|limit|STEP|at|q|\[.*|ids\.join\(','\))$`)
)

// sqlStatements returns the statements in a script, with each ${...} replaced
// by SQL of the shape the page puts there.
func sqlStatements(t *testing.T, src string) []sqlStatement {
	t.Helper()
	var out []sqlStatement
	for _, at := range sqlStart.FindAllStringIndex(src, -1) {
		x := jsExpander{t: t, src: src, at: at[0]}
		end := jsSkip(src, at[0])
		out = append(out, sqlStatement{
			line:  1 + strings.Count(src[:at[0]], "\n"),
			query: strings.TrimSpace(jsSpace.ReplaceAllString(x.value(src[at[0]:end]), " ")),
		})
	}
	return out
}

// jsExpander works out the text of a JavaScript expression that builds SQL. at
// is where the statement starts: a name means its last declaration before it.
type jsExpander struct {
	t   *testing.T
	src string
	at  int
}

func (x jsExpander) value(expr string) string {
	x.t.Helper()
	expr = strings.TrimSpace(expr)
	if cond := jsTop(expr, '?'); cond >= 0 {
		rest := expr[cond+1:]
		alt := jsTop(rest, ':')
		if v := x.value(rest[:alt]); v != "" {
			return v
		}
		return x.value(rest[alt+1:])
	}
	if strings.ContainsRune("`'\"", rune(expr[0])) && jsSkip(expr, 0) == len(expr) {
		return x.literal(expr)
	}
	if jsNumeric.MatchString(expr) {
		return "1"
	}
	if m := jsCall.FindStringSubmatch(expr); m != nil {
		column := ""
		if c := jsColumn.FindStringSubmatch(expr[len(m[0]):]); c != nil {
			column = c[1]
		}
		switch m[1] {
		case "q", "likePrefix":
			return "'x'"
		case "idList":
			return "(1)"
		case "confIn", "routeConfIn":
			return "('exact','high')"
		case "kindIn":
			return "('CALLS')"
		case "childKey", "keyExpr":
			return "(" + column + ")"
		case "likeCol", "under":
			return column + " LIKE 'x%'"
		case "rollupFrom":
			fn := strings.Index(x.src, "function rollupFrom(")
			ret := fn + strings.Index(x.src[fn:], "return `") + len("return ")
			return jsExpander{t: x.t, src: x.src, at: ret}.value(x.src[ret:jsSkip(x.src, ret)])
		}
	}
	if expr == "order" && !strings.Contains(x.src[max(0, x.at-2500):x.at], "const order = ") {
		return ""
	}
	if jsIdent.MatchString(expr) {
		decl := regexp.MustCompile(`(?:const|,)\s+`+regexp.QuoteMeta(expr)+` = `).FindAllStringIndex(x.src[:x.at], -1)
		if len(decl) > 0 {
			from := decl[len(decl)-1][1]
			end := from
			for end < len(x.src) && x.src[end] != ';' && x.src[end] != ',' {
				end = jsSkip(x.src, end)
			}
			return x.value(x.src[from:end])
		}
	}
	x.t.Fatalf("line %d: the statement holds ${%s}; add what the page puts there to jsExpander.value",
		1+strings.Count(x.src[:x.at], "\n"), expr)
	return ""
}

// literal is the text of a string or template literal.
func (x jsExpander) literal(lit string) string {
	x.t.Helper()
	var b strings.Builder
	for i := 1; i < len(lit)-1; i++ {
		switch {
		case lit[i] == '\\':
			i++
			b.WriteByte(lit[i])
		case lit[0] == '`' && strings.HasPrefix(lit[i:], "${"):
			end := jsSkip(lit, i+1)
			b.WriteString(x.value(lit[i+2 : end-1]))
			i = end - 1
		default:
			b.WriteByte(lit[i])
		}
	}
	return b.String()
}

// jsSkip returns the index after the literal, the bracketed group or the single
// character at i.
func jsSkip(s string, i int) int {
	switch open := s[i]; open {
	case '`', '\'', '"':
		for i++; i < len(s) && s[i] != open; {
			switch {
			case s[i] == '\\':
				i += 2
			case open == '`' && strings.HasPrefix(s[i:], "${"):
				i = jsSkip(s, i+1)
			default:
				i++
			}
		}
	case '(', '[', '{':
		for i++; i < len(s) && !strings.ContainsRune(")]}", rune(s[i])); {
			i = jsSkip(s, i)
		}
	}
	return min(i+1, len(s))
}

// jsTop is the index of c in s outside every literal and bracket, or -1.
func jsTop(s string, c byte) int {
	for i := 0; i < len(s); i = jsSkip(s, i) {
		if s[i] == c {
			return i
		}
	}
	return -1
}
