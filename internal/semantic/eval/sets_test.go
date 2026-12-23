package eval

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The committed query sets must stay true to the code they describe: every
// expected symbol is declared in the file it names. A rename that breaks a
// query fails here, not as a silent recall drop.

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestCommittedQuerySetsAreLargeEnoughAndLabelled(t *testing.T) {
	for _, c := range []struct {
		file string
		min  int
	}{{"graphlume.json", 60}, {"payment-platform.json", 30}} {
		set, err := LoadSet(filepath.Join("testdata", c.file))
		if err != nil {
			t.Fatal(err)
		}
		if len(set.Queries) < c.min {
			t.Errorf("%s: %d queries, want at least %d", c.file, len(set.Queries), c.min)
		}
		kinds := map[string]int{}
		for _, q := range set.Queries {
			kinds[q.Kind]++
		}
		if kinds[KindNL] == 0 || kinds[KindIdent] == 0 {
			t.Errorf("%s: kinds %v, want both nl and ident", c.file, kinds)
		}
	}
}

func TestCommittedExpectationsNameDeclaredSymbols(t *testing.T) {
	root := repoRoot(t)
	for file, base := range map[string]string{
		"graphlume.json":        root,
		"payment-platform.json": filepath.Join(root, "fixtures", "payment-platform"),
	} {
		set, err := LoadSet(filepath.Join("testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range set.Queries {
			for _, e := range q.Expect {
				if err := declared(filepath.Join(base, filepath.FromSlash(e.Path)), e.Symbol); err != nil {
					t.Errorf("%s %s: %v", file, q.ID, err)
				}
			}
		}
	}
}

// declared reports whether the file at path declares symbol ("Name" or
// "Type.member").
func declared(path, symbol string) error {
	src, err := os.ReadFile(path) // #nosec G304 -- a path from a committed test fixture
	if err != nil {
		return err
	}
	owner, name := "", symbol
	if i := strings.LastIndex(symbol, "."); i >= 0 {
		owner, name = symbol[:i], symbol[i+1:]
	}
	q := regexp.QuoteMeta
	var pats []string
	switch filepath.Ext(path) {
	case ".go":
		if owner != "" {
			pats = []string{`(?m)^func \(\w*\s*\*?` + q(owner) + `(\[[^\]]*\])?\) ` + q(name) + `\b`}
		} else {
			pats = []string{`(?m)^func ` + q(name) + `\b`, `(?m)^(type )?\s*` + q(name) + ` (struct|interface|func|=|\w)`}
		}
	case ".sql":
		pats = []string{`(?i)CREATE TABLE\s+` + q(name) + `\b`}
	default:
		pats = []string{`\b(class|interface|enum|def|function)\s+` + q(name) + `\b`, `\b` + q(name) + `\s*\(`}
		if owner != "" && !regexp.MustCompile(`\b(class|interface)\s+`+q(owner)+`\b`).Match(src) {
			return fmt.Errorf("%s does not declare %s", path, owner)
		}
	}
	for _, p := range pats {
		if regexp.MustCompile(p).Match(src) {
			return nil
		}
	}
	return fmt.Errorf("%s does not declare %s", path, symbol)
}

// TestQuerySetNamesDeclaredSymbols checks a query set kept outside the
// repository against its corpus: GRAPHLUME_EVAL_QUERIES and
// GRAPHLUME_EVAL_SET_ROOT.
func TestQuerySetNamesDeclaredSymbols(t *testing.T) {
	setPath, root := os.Getenv("GRAPHLUME_EVAL_QUERIES"), os.Getenv("GRAPHLUME_EVAL_SET_ROOT")
	if setPath == "" || root == "" {
		t.Skip("set GRAPHLUME_EVAL_QUERIES and GRAPHLUME_EVAL_SET_ROOT")
	}
	set, err := LoadSet(setPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range set.Queries {
		for _, e := range q.Expect {
			if err := declared(filepath.Join(root, filepath.FromSlash(e.Path)), e.Symbol); err != nil {
				t.Errorf("%s: %v", q.ID, err)
			}
		}
	}
}

func TestDeclaredRefusesWhatTheFileDoesNotDeclare(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	g := write("a.go", "package a\n\ntype T struct{}\n\nfunc (t *T) M() {}\n\nfunc F() {}\n// G is only mentioned.\n")
	py := write("a.py", "class C:\n    def m(self):\n        pass\n\ndef f():\n    pass\n")
	for _, c := range []struct {
		path, sym string
		ok        bool
	}{
		{g, "T.M", true}, {g, "F", true}, {g, "T", true}, {g, "G", false}, {g, "U.M", false},
		{py, "C.m", true}, {py, "f", true}, {py, "D.m", false}, {py, "g", false},
	} {
		if err := declared(c.path, c.sym); (err == nil) != c.ok {
			t.Errorf("declared(%s, %s) = %v, want ok=%v", filepath.Base(c.path), c.sym, err, c.ok)
		}
	}
}
