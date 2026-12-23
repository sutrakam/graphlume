package deps

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the deps golden files")

// readFixture loads a fixture tree as a name-to-content map.
func readFixture(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// dumpStore renders every stored package and symbol, one line each, in the
// store's own order.
func dumpStore(t *testing.T, s *Store) string {
	t.Helper()
	ctx := context.Background()
	st, err := s.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, p := range st.List {
		fmt.Fprintf(&b, "package %s %s %s (module %s, %d files skipped)\n", p.Ecosystem, p.ImportPath, p.Version, p.Module, p.FilesSkipped)
		r := lookup(t, s, Query{Ecosystem: p.Ecosystem, ImportPath: p.ImportPath, Limit: 1000})
		for _, sym := range r.Symbols {
			name := sym.Name
			if sym.Container != "" {
				name = sym.Container + "." + name
			}
			fmt.Fprintf(&b, "  %s %s [%s] %s:%d\n    sig: %s\n    doc: %s\n",
				sym.Kind, name, sym.Confidence, sym.File, sym.Line, sym.Signature, sym.Doc)
		}
	}
	return b.String()
}

func checkGolden(t *testing.T, path, got string) {
	t.Helper()
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if got != string(want) {
		t.Fatalf("deps.db differs from %s (run with -update after checking the change):\n--- got\n%s\n--- want\n%s", path, got, want)
	}
}

// goldenGoStore selects, reads and stores the fixture Go module from a
// module cache, end to end through the go command.
func goldenGoStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	cache := t.TempDir()
	writeModule(t, cache, "example.com/payments", "v1.4.0", readFixture(t, filepath.Join("testdata", "golden", "go", "payments")))
	root := fixtureRepo(t, "module example.com/shop\n\ngo 1.21\n\nrequire example.com/payments v1.4.0\n")

	sel, err := SelectGo(ctx, root, []string{"example.com/payments", "example.com/payments/refund", "context"},
		GoOptions{Env: goEnv(cache)})
	if err != nil {
		t.Fatal(err)
	}
	if len(sel.Candidates) != 2 || len(sel.Missing)+len(sel.Excluded) != 0 {
		t.Fatalf("selection = %+v, want the two imported packages", sel)
	}
	return filled(t, sel)
}

// goldenNPMStore selects and stores the fixture npm packages from
// node_modules: one that ships .d.ts files, which are read instead of its
// JavaScript, and one that ships none, whose entry point's exports are read.
func goldenNPMStore(t *testing.T) *Store {
	t.Helper()
	root := npmRepo(t, `{"name": "shop", "dependencies": {"@acme/payments": "^2.3.0", "tiny-js": "1.0.0"}}`,
		npmLock("@acme/payments", "2.3.1", "tiny-js", "1.0.0"))
	writeNodeModule(t, root, "@acme/payments", "", readFixture(t, filepath.Join("testdata", "golden", "npm", "acme-payments")))
	writeNodeModule(t, root, "tiny-js", "", readFixture(t, filepath.Join("testdata", "golden", "npm", "tiny-js")))

	sel, err := SelectNPM(root, []string{"@acme/payments", "@acme/payments/resources/charges", "tiny-js", "fs", "./local"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sel.Candidates) != 2 || len(sel.Missing)+len(sel.Excluded) != 0 {
		t.Fatalf("selection = %+v, want the two declared packages", sel)
	}
	return filled(t, sel)
}

// goldenPythonStore selects and stores the fixture distribution from a
// virtualenv's site-packages: .pyi stubs are read instead of the module
// they describe, private and test modules are not read, and docstrings are
// the doc lines.
func goldenPythonStore(t *testing.T) *Store {
	t.Helper()
	root, site := pythonRepo(t, "[project]\nname = \"shop\"\ndependencies = [\n  \"acme-pay>=3.0\",\n]\n", uvLock("acme-pay", "3.1.0"))
	writeDist(t, site, "acme-pay", "3.1.0", "acmepay", readFixture(t, filepath.Join("testdata", "golden", "python", "acmepay")))

	sel, err := SelectPython(root, []string{"acmepay", "acmepay.client", "os", ".sibling"}, PythonOptions{Env: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if len(sel.Candidates) != 1 || len(sel.Missing)+len(sel.Excluded) != 0 {
		t.Fatalf("selection = %+v, want acmepay", sel)
	}
	return filled(t, sel)
}

func filled(t *testing.T, sel Selection) *Store {
	t.Helper()
	s, _ := newStore(t)
	if _, err := s.Fill(context.Background(), sel, FillOptions{MaxBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	return s
}

// The goldens compare everything deps.db holds after a fill with a golden
// file: which packages, which exported declarations, their signatures,
// kinds, first doc lines and places.

func TestDepsGoGolden(t *testing.T) {
	checkGolden(t, filepath.Join("testdata", "golden", "go.golden"), dumpStore(t, goldenGoStore(t)))
}

func TestDepsNPMGolden(t *testing.T) {
	checkGolden(t, filepath.Join("testdata", "golden", "npm.golden"), dumpStore(t, goldenNPMStore(t)))
}

func TestDepsPythonGolden(t *testing.T) {
	checkGolden(t, filepath.Join("testdata", "golden", "python.golden"), dumpStore(t, goldenPythonStore(t)))
}
