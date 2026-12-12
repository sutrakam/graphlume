package parse

import (
	"bytes"
	"github.com/satyendrakumarsingh/graphlume/internal/langdetect"
	"strings"
	"testing"
)

func TestBOMStrippedForCSharp(t *testing.T) {
	const body = "class A\n{\n    void M() { Foo(); }\n}\n"
	plain := parse(t, "a.cs", body)
	marked := parse(t, "a.cs", "\xEF\xBB\xBF"+body)
	if marked.Status != plain.Status {
		t.Fatalf("status with BOM = %v, without = %v", marked.Status, plain.Status)
	}
	var a, b []string
	for _, s := range plain.Symbols {
		a = append(a, s.Name+" "+string(s.Kind))
	}
	for _, s := range marked.Symbols {
		b = append(b, s.Name+" "+string(s.Kind))
	}
	if strings.Join(a, ",") != strings.Join(b, ",") || len(a) == 0 {
		t.Fatalf("symbols with BOM = %v, without = %v", b, a)
	}
	// the mark is blanked in place: later lines keep their numbers
	for i := range plain.Symbols {
		if plain.Symbols[i].Range.Start.Line != marked.Symbols[i].Range.Start.Line || plain.Symbols[i].Range.End != marked.Symbols[i].Range.End {
			t.Fatalf("line moved for %s", plain.Symbols[i].Name)
		}
	}
}

func TestBOMBlankedKeepsLength(t *testing.T) {
	in := []byte("\xEF\xBB\xBF#if A\n#endif\n")
	out := langdetect.BlankBOM(in)
	if len(out) != len(in) || !bytes.HasPrefix(out, []byte("   #if A")) {
		t.Fatalf("got %q", out)
	}
	if in[0] != 0xEF {
		t.Fatal("input modified")
	}
	if got := langdetect.BlankBOM([]byte("x")); string(got) != "x" {
		t.Fatalf("no mark: %q", got)
	}
}

// A mark in front of line 1 must not change what the embedded-code and
// template scanners find there: the same text, three columns to the right.
func TestBOMBlankedForEmbeddedAndTemplates(t *testing.T) {
	const mark = "\xEF\xBB\xBF"
	cases := []struct{ path, src string }{
		{"Small.razor", "@code { int Twice(int x) { return x * 2; } }\n"},
		{"Views/Order.cshtml", "@model Shop.Order\n<p>@Model.Total()</p>\n"},
		{"views/page.hbs", "{{title}}{{#each items}}{{/each}}\n"},
	}
	for _, c := range cases {
		plain := parseAsIndexed(t, c.path, c.src)
		marked := parseAsIndexed(t, c.path, mark+c.src)
		want := locs(plain)
		got := locs(marked)
		if len(want) == 0 {
			t.Fatalf("%s: nothing found without the mark", c.path)
		}
		if len(got) != len(want) {
			t.Fatalf("%s: with mark %v, without %v", c.path, got, want)
		}
		if c.path == "Views/Order.cshtml" {
			// the first-line @model directive still names the owner
			for _, r := range marked.References {
				if r.Name == "Total" && r.Receiver != "Order" {
					t.Errorf("owner of Total with mark = %q, want Order", r.Receiver)
				}
			}
		}
		for k, at := range want {
			if got[k] != at && got[k] != [2]int{at[0], at[1] + 3} {
				t.Errorf("%s: %s at %v with mark, %v without", c.path, k, got[k], at)
			}
		}
	}
}

func locs(res *Result) map[string][2]int {
	m := map[string][2]int{}
	for _, s := range res.Symbols {
		m["s:"+s.Name] = [2]int{s.Range.Start.Line, s.Range.Start.Col}
	}
	for _, r := range res.References {
		m["r:"+r.Name] = [2]int{r.Range.Start.Line, r.Range.Start.Col}
	}
	return m
}

// The grammar must not see the mark: for each language a first-line construct
// that a raw 0xEF in front of it would hide parses the same with the mark.
func TestBOMNotSeenByGrammars(t *testing.T) {
	const mark = "\xEF\xBB\xBF"
	cases := []struct{ path, src string }{
		{"a.py", "def first():\n    pass\n"},
		{"a.go", "package main\nfunc First() {}\n"},
		{"a.rb", "def first\nend\n"},
		{"a.cs", "class First { }\n"},
		{"a.js", "function first() {}\n"},
		{"a.java", "class First { }\n"},
		{"a.php", "<?php\nfunction first() {}\n"},
	}
	for _, c := range cases {
		plain := parse(t, c.path, c.src)
		marked := parse(t, c.path, mark+c.src)
		a, b := locs(plain), locs(marked)
		if len(a) == 0 {
			t.Fatalf("%s: nothing parsed without the mark", c.path)
		}
		if len(a) != len(b) {
			t.Errorf("%s: with mark %v, without %v", c.path, b, a)
		}
	}
}
