package gotypes

import (
	"context"
	"os"
	"testing"
)

// The overlay's text, not the file on disk, decides whether a file is built
// and which package it belongs to.
func TestOverlayDecidesBuildConstraintsAndPackageClause(t *testing.T) {
	needGoroot(t)
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod":      "module example.com/app\n\ngo 1.22\n",
		"a/a.go":      "package a\n\nfunc F() {}\n",
		"a/b.go":      "//go:build ignore\n\npackage a\n",
		"a/a_test.go": "package unrelated\n",
	})
	overlay := map[string][]byte{
		"a/b.go":      []byte("package a\n\nvar Y int = \"overlay b\"\n"),
		"a/a_test.go": []byte("package a\n\nvar Z int = \"overlay test\"\n"),
	}
	res, err := Check(context.Background(), Options{Root: root, Env: os.Getenv, Overlay: overlay, CollectErrors: true})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, te := range res.TypeErrors {
		seen[te.Path] = true
		t.Logf("%+v", te)
	}
	for _, f := range []string{"a/b.go", "a/a_test.go"} {
		if !seen[f] {
			t.Errorf("the overlay of %s was not checked; type errors %+v", f, res.TypeErrors)
		}
	}
}

// A //line directive names the file code was generated from; a type error is
// still reported at the repository file and line that hold it.
func TestTypeErrorIgnoresLineDirectives(t *testing.T) {
	needGoroot(t)
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.22\n",
		"g/g.go": "package g\n\n//line /outside/parser.y:100\nvar Y int = \"generated\"\n",
	})
	res, err := Check(context.Background(), Options{Root: root, Env: os.Getenv, CollectErrors: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.TypeErrors) == 0 {
		t.Fatal("the type error behind a //line directive was dropped")
	}
	if te := res.TypeErrors[0]; te.Path != "g/g.go" || te.Line != 4 {
		t.Errorf("type error at %s:%d, want g/g.go:4", te.Path, te.Line)
	}
}
