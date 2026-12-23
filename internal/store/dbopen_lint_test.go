package store

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// rawOpeners are the os functions that create a file descriptor on, or
// rewrite, a path.
var rawOpeners = map[string]bool{
	"Open": true, "OpenFile": true, "ReadFile": true, "Create": true, "WriteFile": true, "Truncate": true,
}

// dbPathArg matches an argument that names the index or one of its WAL files.
var dbPathArg = regexp.MustCompile(`(\.db"|-wal"|-shm"|\bIndexFile\b|\bindexArtifactDB\b|\bdbPath\b|\bDBPath\(\))`)

// rawDBOpens lists the os.<opener>(<db path>) calls in one Go file.
func rawDBOpens(t *testing.T, path string) []string {
	t.Helper()
	src, err := os.ReadFile(path) //nolint:gosec // a source file of this repository
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || pkg.Name != "os" || !rawOpeners[sel.Sel.Name] {
			return true
		}
		arg := string(src[fset.Position(call.Args[0].Pos()).Offset:fset.Position(call.Args[0].End()).Offset])
		// A sidecar lock file beside the index is not the index.
		if strings.Contains(arg, `".lock"`) {
			return true
		}
		if dbPathArg.MatchString(arg) {
			out = append(out, fmt.Sprintf("%s: os.%s(%s)", fset.Position(call.Pos()), sel.Sel.Name, arg))
		}
		return true
	})
	return out
}

// TestNothingOpensTheIndexFileDirectly: outside internal/store, no code opens
// index.db or its -wal/-shm with the os package. Closing such a descriptor
// drops the process's SQLite locks on the file (POSIX advisory locks are
// per process, not per descriptor). Stat, Rename and Remove do not open a
// descriptor and are allowed; reading or copying the database goes through
// SQLite (VACUUM INTO, the backup API).
func TestNothingOpensTheIndexFileDirectly(t *testing.T) {
	root := filepath.Join("..", "..")
	self := filepath.Join(root, "internal", "store")
	var hits []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "testdata", "vendor", ".graphlume", ".claude", "dist":
				return filepath.SkipDir
			}
			if filepath.Clean(p) == filepath.Clean(self) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		hits = append(hits, rawDBOpens(t, p)...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) > 0 {
		t.Errorf("code outside internal/store opens the index file with the os package; "+
			"closing that descriptor releases SQLite's locks on it. Use os.Stat, or go through store:\n  %s",
			strings.Join(hits, "\n  "))
	}
}

// TestRawDBOpenMatcher keeps the lint honest: it must flag what it exists to
// flag, and pass what it must not.
func TestRawDBOpenMatcher(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.go")
	src := `package x

import "os"

func f(dbPath, cfgPath string) {
	_, _ = os.Open(dbPath)
	_, _ = os.ReadFile(dbPath + "-wal")
	_, _ = os.Open(cfgPath)
	_, _ = os.Stat(dbPath)
	_, _ = os.OpenFile(dbPath+".lock", os.O_CREATE, 0o600)
}
`
	if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	got := rawDBOpens(t, p)
	if len(got) != 2 {
		t.Fatalf("flagged %d calls, want 2 (os.Open(dbPath), os.ReadFile(dbPath+\"-wal\")): %v", len(got), got)
	}
}
