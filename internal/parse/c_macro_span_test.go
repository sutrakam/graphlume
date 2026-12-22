package parse

import "testing"

// A `#define` ends with its newline, which tree-sitter puts at column 0 of the
// next line. A definition's span ending there covered the line after it, so a
// directive or a call on that line was attributed to the macro: Unity's
// `#if USING_SPY_AS(UNITY_OUTPUT_CHAR)` under `#define SECOND_PARAM(a, b, ...) b`
// made SECOND_PARAM a caller of USING_SPY_AS.
func TestCMacroSpanEndsOnItsOwnLastLine(t *testing.T) {
	res := parse(t, "t.c", "#define A(a, b) SP(a, b, x)\n#define SP(a, b, ...) b\n#if A(1, 2)\n#endif\n#define LONG(x) \\\n    g(x); \\\n    h(x)\nint after;\n")
	want := map[string][2]int{"A": {1, 1}, "SP": {2, 2}, "LONG": {5, 7}}
	for _, s := range res.Symbols {
		w, ok := want[s.Name]
		if !ok {
			continue
		}
		delete(want, s.Name)
		if s.Range.Start.Line != w[0] || s.Range.End.Line != w[1] {
			t.Errorf("%s spans lines %d-%d, want %d-%d", s.Name, s.Range.Start.Line, s.Range.End.Line, w[0], w[1])
		}
		if s.Range.End.Col == 0 {
			t.Errorf("%s ends at column 0 of line %d", s.Name, s.Range.End.Line)
		}
		if s.Name == "A" && s.Range.End.Col != len("#define A(a, b) SP(a, b, x)") {
			t.Errorf("A ends at column %d, want the end of its line", s.Range.End.Col)
		}
	}
	for n := range want {
		t.Errorf("no symbol %s", n)
	}
}
