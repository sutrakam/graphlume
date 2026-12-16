package parse

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ts "github.com/odvcencio/gotreesitter"
)

// The index answers what NamedDescendantForByteRange answers, for the range
// of every node of every fixture file and for ranges that start or end
// between nodes, in every language with a fixture; and every node's
// Children() are its Child(i), in order.
func TestDescIndexMatchesTheLibrary(t *testing.T) {
	languages := languageFixtures(t)
	checked := 0
	for _, language := range languages {
		p, err := parserForLanguage(language)
		if err != nil {
			continue
		}
		gp, ok := p.(*genericParser)
		if !ok || gp.lang == nil {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(langFixtureRoot, language, "*"))
		for _, f := range files {
			if strings.HasSuffix(f, ".md") || strings.HasSuffix(f, ".tsv") {
				continue
			}
			src, err := os.ReadFile(f)
			if err != nil || len(src) == 0 {
				continue
			}
			_, tree, _, err := gp.parseTree(context.Background(), src)
			if err != nil || tree == nil {
				continue
			}
			root := tree.RootNode()
			idx := newDescIndex(root)
			var ranges [][2]uint32
			var walk func(n *ts.Node)
			walk = func(n *ts.Node) {
				ranges = append(ranges, [2]uint32{n.StartByte(), n.EndByte()})
				kids := n.Children()
				// The walkers of this package read a node's children as one
				// slice (Child(i) walks the children from the first from
				// v0.59 on); the slice is the children by index.
				if len(kids) != n.ChildCount() {
					t.Fatalf("%s: %s has %d children by index and %d as a slice", f, describeNode(n, gp.lang), n.ChildCount(), len(kids))
				}
				for i, c := range kids {
					if !sameNode(c, n.Child(i)) {
						t.Fatalf("%s: child %d of %s is %s as a slice and %s by index", f, i, describeNode(n, gp.lang), describeNode(c, gp.lang), describeNode(n.Child(i), gp.lang))
					}
					walk(c)
				}
			}
			walk(root)
			for at := uint32(0); at < uint32(len(src)); at += 7 {
				ranges = append(ranges, [2]uint32{at, at}, [2]uint32{at, min(at+5, uint32(len(src)))})
			}
			for _, r := range ranges {
				want := root.NamedDescendantForByteRange(r[0], r[1])
				got := idx.named(r[0], r[1])
				if !sameNode(want, got) {
					t.Fatalf("%s: [%d,%d] library %s, index %s", f, r[0], r[1], describeNode(want, gp.lang), describeNode(got, gp.lang))
				}
				checked++
			}
			tree.Release()
		}
	}
	if checked == 0 {
		t.Fatal("nothing was checked")
	}
}

func sameNode(a, b *ts.Node) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.StartByte() == b.StartByte() && a.EndByte() == b.EndByte() && a.Symbol() == b.Symbol() && a.IsNamed() == b.IsNamed()
}

func describeNode(n *ts.Node, lang *ts.Language) string {
	if n == nil {
		return "nil"
	}
	return n.Type(lang) + "@" + fmt.Sprintf("%d-%d", n.StartByte(), n.EndByte())
}
