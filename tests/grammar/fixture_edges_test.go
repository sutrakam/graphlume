package grammar

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/sutrakam/graphlume/internal/cli"
	"github.com/sutrakam/graphlume/internal/parse"
)

// Audit 6.1 check 6, third part: every Typed and Resolved language has a
// conformance fixture (fixtures/langs/<language>), and indexing that fixture
// on its own yields more than zero CALLS edges and more than zero imports.
//
// GraphLume stores a source file's imports as rows of file_imports, the
// resolver's narrowing signal, and writes no IMPORTS edge for them (IMPORTS
// edges come only from an imported SCIP index), so the import half of the
// check counts file_imports rows. A language whose tier says it reads imports
// and binds calls, with a fixture that shows neither, is a claim with nothing
// behind it.

const fixtureRoot = "../../fixtures/langs"

// noCalls lists the languages that have no call a definition in the fixture
// could be the target of, with the reason. Their imports are still counted.
var noCalls = map[string]string{
	"graphql": "a schema and query language: a field selection is not a call",
	"hcl":     "configuration: its function calls name built-ins, never a definition in the repository",
	"proto":   "an interface definition language: an rpc declares a method, nothing in the file calls one",
}

// noImports lists the languages that have no import statement, with the reason.
var noImports = map[string]string{
	"apex":    "Apex has no import statement: every class in the org is in scope by name",
	"graphql": "GraphQL has no import statement in the specification; the #import comment convention is a tooling extension the fixture does not use",
}

func TestEveryTypedAndResolvedFixtureHasCallsAndImports(t *testing.T) {
	langs := append(parse.LanguagesInTier(parse.TierTyped), parse.LanguagesInTier(parse.TierResolved)...)
	for _, lang := range langs {
		t.Run(lang, func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(fixtureRoot, lang)
			if _, err := os.Stat(filepath.Join(dir, "expected.tsv")); err != nil {
				t.Fatalf("%s is %s and has no conformance fixture in %s", lang, parse.TierFor(lang), dir)
			}
			calls, imports := indexFixture(t, dir)
			if why, ok := noCalls[lang]; ok {
				if calls > 0 {
					t.Errorf("%s is listed in noCalls (%s) but its fixture has %d CALLS edges: remove it", lang, why, calls)
				}
			} else if calls == 0 {
				t.Errorf("%s: the fixture indexed on its own has no CALLS edge", lang)
			}
			if why, ok := noImports[lang]; ok {
				if imports > 0 {
					t.Errorf("%s is listed in noImports (%s) but its fixture has %d imports: remove it", lang, why, imports)
				}
			} else if imports == 0 {
				t.Errorf("%s: the fixture indexed on its own records no import", lang)
			}
		})
	}
}

// indexFixture copies a fixture to a fresh project, runs init, index and
// resolve on it in-process, and counts CALLS edges and file_imports rows.
// The fixture is copied because the walker treats a path under fixtures/ as
// a test fixture of the repository it sits in.
func indexFixture(t *testing.T, dir string) (calls, imports int) {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(dir)); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve"}} {
		cmd := cli.NewRoot()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"--project", root, "--quiet"}, args...))
		if err := cmd.ExecuteContext(context.Background()); err != nil {
			t.Fatalf("graphlume %s: %v\n%s", strings.Join(args, " "), err, out.String())
		}
	}
	db, err := sql.Open("sqlite", filepath.Join(root, ".graphlume", "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM edges_v WHERE kind = 'CALLS'),
		(SELECT COUNT(*) FROM file_imports)`).Scan(&calls, &imports); err != nil {
		t.Fatal(err)
	}
	return calls, imports
}
