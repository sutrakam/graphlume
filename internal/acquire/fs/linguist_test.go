package fs

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// TestLinguistGeneratedHonoured checks that the root .gitattributes marks files
// as generated (linguist-generated) and vendored (linguist-vendored) the way
// GitHub's linguist does: patterns are gitignore-style, the last matching line
// wins for each attribute, and "-attr" or "attr=false" clears it.
func TestLinguistGeneratedHonoured(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		".gitattributes": "# comment line\n" +
			"\n" +
			"*.pb.txt linguist-generated\n" +
			"gen/** linguist-generated=true\n" +
			"vendor/** linguist-vendored\n" +
			"docs/x.md linguist-vendored=false\n" +
			"api/keep.go linguist-generated\n" +
			"api/keep.go -linguist-generated\n" +
			"api/both.go linguist-generated linguist-vendored\n" +
			"api/both.go !linguist-vendored\n",
		"src/a.pb.txt":    "x\n",
		"gen/x/y.go":      "package x\n",
		"vendor/lib/z.go": "package lib\n",
		"docs/x.md":       "# doc\n",
		"api/keep.go":     "package api\n",
		"api/both.go":     "package api\n",
		"main.go":         "package main\n",
	})
	w, err := NewWalker(root, config.Defaults())
	if err != nil {
		t.Fatalf("NewWalker: %v", err)
	}

	cases := []struct {
		rel               string
		generated, vendor bool
	}{
		{"src/a.pb.txt", true, false},
		{"gen/x/y.go", true, false},
		{"vendor/lib/z.go", false, true},
		{"docs/x.md", false, false},
		{"api/keep.go", false, false},
		{"api/both.go", true, false},
		{"main.go", false, false},
	}
	for _, c := range cases {
		gen, ven := w.LinguistClass(c.rel)
		if gen != c.generated || ven != c.vendor {
			t.Errorf("LinguistClass(%q) = generated %v, vendored %v; want %v, %v",
				c.rel, gen, ven, c.generated, c.vendor)
		}
	}
}

// TestLinguistAbsentGitattributes checks that a repository with no
// .gitattributes classifies nothing as generated or vendored.
func TestLinguistAbsentGitattributes(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeTree(t, root, map[string]string{"vendor/z.go": "package z\n"})
	w, err := NewWalker(root, config.Defaults())
	if err != nil {
		t.Fatalf("NewWalker: %v", err)
	}
	if gen, ven := w.LinguistClass("vendor/z.go"); gen || ven {
		t.Errorf("LinguistClass with no .gitattributes = %v, %v; want false, false", gen, ven)
	}
}
