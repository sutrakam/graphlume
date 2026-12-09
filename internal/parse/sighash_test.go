package parse

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// hashesOf parses src as file and returns the signature and body hash of the
// definition named name.
func hashesOf(t *testing.T, file, src, name string) (sig, body int64) {
	t.Helper()
	p := NewRegistry().ForFile(file)
	if p == nil {
		t.Fatalf("no parser for %s", file)
	}
	res, err := p.Parse(context.Background(), file, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range res.Symbols {
		if s.Name == name && s.Kind != model.EntityKind("") {
			if s.SigHash == 0 || s.BodyHash == 0 {
				t.Fatalf("%s in %s: sig_hash %d, body_hash %d; want both computed", name, file, s.SigHash, s.BodyHash)
			}
			return s.SigHash, s.BodyHash
		}
	}
	t.Fatalf("%s: no definition %q in %+v", file, name, res.Symbols)
	return 0, 0
}

// TestSigHashCoversDeclarationNotBody: sig_hash moves with what a caller can
// see (parameters, results, receiver, type parameters, visibility,
// decorators) and body_hash with the body alone. Whitespace and line moves
// change neither.
func TestSigHashCoversDeclarationNotBody(t *testing.T) {
	for _, tc := range []struct {
		name, file, name0, before, after string
		sigMoves, bodyMoves              bool
	}{
		{"go body", "a.go", "F", "package p\n\nfunc F(x int) int {\n\treturn x\n}\n",
			"package p\n\nfunc F(x int) int {\n\ty := x + 1\n\treturn y\n}\n", false, true},
		{"go moved down and reindented", "a.go", "F", "package p\n\nfunc F(x int) int {\n\treturn x\n}\n",
			"package p\n\n// F is moved.\n\nfunc F(x  int)  int {\n\treturn x\n}\n", false, false},
		{"go parameter type", "a.go", "F", "package p\n\nfunc F(x int) int {\n\treturn 1\n}\n",
			"package p\n\nfunc F(x string) int {\n\treturn 1\n}\n", true, false},
		{"go result", "a.go", "F", "package p\n\nfunc F() int {\n\treturn 1\n}\n",
			"package p\n\nfunc F() int64 {\n\treturn 1\n}\n", true, false},
		{"go receiver", "a.go", "M", "package p\n\ntype T struct{}\n\nfunc (t T) M() int {\n\treturn 1\n}\n",
			"package p\n\ntype T struct{}\n\nfunc (t *T) M() int {\n\treturn 1\n}\n", true, false},
		{"go type parameters", "a.go", "F", "package p\n\nfunc F[V any](v V) V {\n\treturn v\n}\n",
			"package p\n\nfunc F[V comparable](v V) V {\n\treturn v\n}\n", true, false},
		{"java visibility", "A.java", "m", "class A {\n  void m() {\n    run();\n  }\n}\n",
			"class A {\n  private void m() {\n    run();\n  }\n}\n", true, false},
		{"python decorator", "a.py", "f", "def f(x):\n    return x\n",
			"@cached\ndef f(x):\n    return x\n", true, false},
		{"python body", "a.py", "f", "@cached\ndef f(x):\n    return x\n",
			"@cached\ndef f(x):\n    y = x\n    return y\n", false, true},
		{"typescript body", "a.ts", "f", "export function f(a: number): number {\n  return a;\n}\n",
			"export function f(a: number): number {\n  const b = a;\n  return b;\n}\n", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s0, b0 := hashesOf(t, tc.file, tc.before, tc.name0)
			s1, b1 := hashesOf(t, tc.file, tc.after, tc.name0)
			if (s0 != s1) != tc.sigMoves {
				t.Errorf("sig_hash moved: %v, want %v", s0 != s1, tc.sigMoves)
			}
			if (b0 != b1) != tc.bodyMoves {
				t.Errorf("body_hash moved: %v, want %v", b0 != b1, tc.bodyMoves)
			}
		})
	}
}
