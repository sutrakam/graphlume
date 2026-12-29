package pipeline

import (
	"context"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// affectedFixture is one module and the edits made to it, each applied on its
// own to a fresh copy. narrow names the edits whose scope must leave a package
// out, so the test proves the scope was taken and not widened to everything.
// unchecked names those that change only comments, which owe no type check
// (commentedit.go).
type affectedFixture struct {
	files  map[string]string
	edits  map[string]map[string]string // "" deletes the file
	narrow map[string]bool

	unchecked map[string]bool
}

var affectedFixtures = map[string]affectedFixture{
	"chain": {
		files: map[string]string{
			"go.mod":      "module example.com/p\n\ngo 1.22\n",
			"a/a.go":      "package a\n\nfunc A() int { return helper() }\n\nfunc helper() int { return 1 }\n",
			"b/b.go":      "package b\n\nimport \"example.com/p/a\"\n\nfunc B() int { return a.A() }\n",
			"c/c.go":      "package c\n\nimport \"example.com/p/b\"\n\nfunc C() int { return b.B() }\n",
			"d/d.go":      "package d\n\nfunc D() int { return e() }\n\nfunc e() int { return 2 }\n",
			"a/a_test.go": "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { _ = A() }\n",
		},
		edits: map[string]map[string]string{
			"a body edit":           {"a/a.go": "package a\n\nfunc A() int { return helper() + 1 }\n\nfunc helper() int { return 1 }\n"},
			"a signature change":    {"a/a.go": "package a\n\nfunc A() int64 { return int64(helper()) }\n\nfunc helper() int { return 1 }\n", "b/b.go": "package b\n\nimport \"example.com/p/a\"\n\nfunc B() int { return int(a.A()) }\n"},
			"a new caller":          {"c/c.go": "package c\n\nimport (\n\t\"example.com/p/a\"\n\t\"example.com/p/b\"\n)\n\nfunc C() int { return b.B() + a.A() }\n"},
			"a call removed":        {"b/b.go": "package b\n\nimport \"example.com/p/a\"\n\nfunc B() int { _ = a.A; return 0 }\n"},
			"a leaf file deleted":   {"d/d.go": ""},
			"a new package":         {"n/n.go": "package n\n\nimport \"example.com/p/a\"\n\nfunc N() int { return a.A() }\n"},
			"a function moved down": {"a/a.go": "package a\n\nfunc helper() int { return 1 }\n\nfunc A() int { return helper() }\n"},
			"a comment added":       {"a/a.go": "package a\n\n// A asks helper.\n\nfunc A() int { return helper() }\n\nfunc helper() int { return 1 }\n"},
		},
		narrow:    map[string]bool{"a body edit": true, "a call removed": true, "a function moved down": true},
		unchecked: map[string]bool{"a comment added": true},
	},
	"interfaces": {
		files: map[string]string{
			"go.mod":        "module example.com/q\n\ngo 1.22\n",
			"core/store.go": "package core\n\ntype Store interface {\n\tGet(k string) string\n}\n\nfunc Use(s Store) string { return s.Get(\"k\") }\n",
			"mem/mem.go":    "package mem\n\ntype Mem struct{}\n\nfunc (Mem) Put(k string) {}\n",
			"app/app.go":    "package app\n\nimport (\n\t\"example.com/q/core\"\n\t\"example.com/q/mem\"\n)\n\nfunc Run() { var m mem.Mem; m.Put(\"k\"); _ = core.Use }\n",
			"other/o.go":    "package other\n\nfunc O() {}\n",
		},
		edits: map[string]map[string]string{
			"a method makes a type implement": {"mem/mem.go": "package mem\n\ntype Mem struct{}\n\nfunc (Mem) Put(k string) {}\n\nfunc (Mem) Get(k string) string { return k }\n"},
			"a method body edit":              {"mem/mem.go": "package mem\n\ntype Mem struct{}\n\nfunc (Mem) Put(k string) { _ = k }\n"},
			"the interface gains a method":    {"core/store.go": "package core\n\ntype Store interface {\n\tGet(k string) string\n\tPut(k string)\n}\n\nfunc Use(s Store) string { return s.Get(\"k\") }\n"},
		},
		narrow: map[string]bool{"a method body edit": true},
	},
}

// TestAffectedScopeEqualsFull: under engine.gotypes_scope: affected, an edit
// type-checks only the packages it can change and still ends in the edges, the
// type checker's included, that a full index with a full check holds.
func TestAffectedScopeEqualsFull(t *testing.T) {
	ctx := context.Background()
	scope := config.GoTypesScopeAffected
	for fname, fx := range affectedFixtures {
		for ename, edit := range fx.edits {
			t.Run(fname+"/"+ename, func(t *testing.T) {
				edited := map[string]string{}
				for k, v := range fx.files {
					edited[k] = v
				}
				for k, v := range edit {
					if v == "" {
						delete(edited, k)
					} else {
						edited[k] = v
					}
				}
				full := newHarness(t, edited)
				if _, err := Resolve(ctx, full.reg, full.runID, ResolveOptions{}); err != nil {
					t.Fatal(err)
				}
				if out := CheckGoTypes(ctx, full.reg, full.runID, GoTypesOptions{Root: full.root}); out.Err != nil || !out.Ran || out.Check.Goroot == "" {
					t.Skipf("the type check did not run here: %+v", out)
				}

				inc := newHarness(t, fx.files)
				if _, err := Resolve(ctx, inc.reg, inc.runID, ResolveOptions{}); err != nil {
					t.Fatal(err)
				}
				CheckGoTypes(ctx, inc.reg, inc.runID, GoTypesOptions{Root: inc.root})
				for k, v := range edit {
					if v == "" {
						inc.remove(k)
					} else {
						inc.write(k, v)
					}
				}
				changes, err := Diff(ctx, inc.reg, inc.runID, inc.walker, harnessBuild)
				if err != nil {
					t.Fatal(err)
				}
				st, err := Incremental(ctx, inc.reg, inc.runID, inc.walker, changes, IncrementalOptions{
					Resolve: true, Root: inc.root, GoTypesScope: scope,
				})
				if err != nil {
					t.Fatal(err)
				}
				if fx.narrow[ename] && st.GoTypesFiles == 0 {
					t.Errorf("the type check after %s read every Go file; the default scope (%q) should leave unrelated packages out", ename, scope)
				}
				if fx.unchecked[ename] && (st.CommentOnly != 1 || st.GoTypesFiles != 0) {
					t.Errorf("after %s: %d comment-only files, %d type-checked; want 1 and 0", ename, st.CommentOnly, st.GoTypesFiles)
				}
				diffEdges(t, "edges", inc.edgeSet(), full.edgeSet())
				diffEdges(t, "type-checker edges", inc.compilerEdgesIn(), full.compilerEdgesIn())
			})
		}
	}
}
