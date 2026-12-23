package parse

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// A vendored single-header C library over the size limit: an implementation
// guard around a long run of top-level functions that call each other, one
// call written inside its own `#if`. Parsed in pieces, every definition and
// every call is read, on the file's own lines, and each once.
func TestOversizedCFileIsParsedInPieces(t *testing.T) {
	var b strings.Builder
	b.WriteString("#ifndef LIB_H\n#define LIB_H\nint lib_api(int x);\n#endif\n\n#ifdef LIB_IMPLEMENTATION\n/* a block comment\n} at the margin inside a comment is no boundary\n*/\n")
	const n = 400
	for i := range n {
		fmt.Fprintf(&b, "static int lib_f%d(int x)\n{\n", i)
		if i > 0 {
			fmt.Fprintf(&b, "#if defined(LIB_FAST)\n    x += lib_f%d(x);\n#endif\n", i-1)
		}
		b.WriteString("    return x; /* \"}\" */\n}\n\n")
	}
	b.WriteString("#endif\n")
	src := b.String()
	limit := len(src) / 6

	p := parserFor(t, "lib.h")
	res, pieces, ok := ParsePieces(context.Background(), p, "lib.h", []byte(src), limit)
	if !ok {
		t.Fatal("ParsePieces declined a file of top-level functions")
	}
	if pieces < 6 {
		t.Errorf("pieces = %d, want at least 6 for a file six times the limit", pieces)
	}
	lines := strings.Split(src, "\n")
	defs := map[string]int{}
	for _, s := range res.Symbols {
		if strings.HasPrefix(s.Name, "lib_f") {
			defs[s.Name]++
			if !strings.Contains(lines[s.Range.Start.Line-1], s.Name+"(") {
				t.Errorf("%s at line %d, which reads %q", s.Name, s.Range.Start.Line, lines[s.Range.Start.Line-1])
			}
		}
	}
	calls := map[string]int{}
	for _, r := range res.References {
		if strings.HasPrefix(r.Name, "lib_f") {
			calls[r.Name]++
			if !strings.Contains(lines[r.Range.Start.Line-1], "+= "+r.Name+"(") {
				t.Errorf("call of %s at line %d, which reads %q", r.Name, r.Range.Start.Line, lines[r.Range.Start.Line-1])
			}
		}
	}
	for i := range n {
		name := fmt.Sprintf("lib_f%d", i)
		if defs[name] != 1 {
			t.Errorf("%s defined %d times, want 1", name, defs[name])
		}
		if i < n-1 && calls[name] != 1 {
			t.Errorf("%s called %d times, want 1", name, calls[name])
		}
	}
}

// A piece that starts inside a conditional group gets the group's directives
// before it and an #endif after it, on lines the file leaves to the piece
// before; a piece's text never moves a line.
func TestPieceTextReopensConditionalGroups(t *testing.T) {
	src := "#ifdef IMPL\n#if A\nint f(void)\n{\n  return 1;\n}\n#else\nint g(void)\n{\n  return 2;\n}\n#endif\n#endif\n"
	lines := splitLines([]byte(src))
	cuts, ok := cutPieces(lines, 1, len(src))
	if !ok || len(cuts) != 3 {
		t.Fatalf("cuts = %+v, ok = %v, want three pieces", cuts, ok)
	}
	second := string(pieceText(lines, cuts[1]))
	want := "\n\n\n\n#ifdef IMPL\n#if A\n#else\nint g(void)\n{\n  return 2;\n}\n#endif\n#endif\n"
	if second != want {
		t.Errorf("second piece =\n%q\nwant\n%q", second, want)
	}
	first := string(pieceText(lines, cuts[0]))
	if want := "#ifdef IMPL\n#if A\nint f(void)\n{\n  return 1;\n}\n#endif\n#endif\n"; first != want {
		t.Errorf("first piece =\n%q\nwant\n%q", first, want)
	}
}

// A file with no `}` at the margin has no cut: it is not parsed in pieces,
// and neither is a language other than C and C++.
func TestParsePiecesDeclines(t *testing.T) {
	src := []byte(strings.Repeat("int x = 1;\n", 1000))
	if _, _, ok := ParsePieces(context.Background(), parserFor(t, "a.c"), "a.c", src, len(src)/4); ok {
		t.Error("a file with no top-level boundary was parsed in pieces")
	}
	gosrc := []byte(strings.Repeat("func f() {\n}\n", 1000))
	if _, _, ok := ParsePieces(context.Background(), parserFor(t, "a.go"), "a.go", gosrc, len(gosrc)/4); ok {
		t.Error("a Go file was parsed in pieces")
	}
}
