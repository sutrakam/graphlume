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
