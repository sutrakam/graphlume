package parse

import "testing"

func TestSignatureIsTheDeclarationText(t *testing.T) {
	cases := []struct{ lang, path, src, name, want string }{
		{"go", "a.go", "package a\n\nfunc (s *Server) Handle(ctx context.Context,\n\treq *Request) (*Response, error) {\n\treturn nil, nil\n}\n",
			"Handle", "func (s *Server) Handle(ctx context.Context, req *Request) (*Response, error)"},
		{"go", "b.go", "package a\n\ntype Store struct {\n\tdb int\n}\n", "Store", "type Store struct"},
		{"python", "a.py", "@cached\ndef load_spec(path: str,\n              strict: bool = True) -> Spec:\n    return Spec()\n",
			"load_spec", "def load_spec(path: str, strict: bool = True) -> Spec"},
		{"java", "A.java", "class A {\n  @Override\n  public Order find(long id) throws NotFound {\n    return null;\n  }\n}\n",
			"find", "public Order find(long id) throws NotFound"},
		{"typescript", "a.ts", "export function total(items: {price: number}[]): number {\n  return 0;\n}\n",
			"total", "export function total(items: {price: number}[]): number"},
	}
	for _, c := range cases {
		res := parseSource(t, c.lang, c.path, c.src)
		found := false
		for _, s := range res.Symbols {
			if s.Name == c.name {
				found = true
				if s.Signature != c.want {
					t.Errorf("%s %s: signature %q, want %q", c.lang, c.name, s.Signature, c.want)
				}
			}
		}
		if !found {
			t.Errorf("%s: no symbol %s", c.lang, c.name)
		}
	}
}

func TestSignatureIsBounded(t *testing.T) {
	long := "def f(" + stringsRepeat("a, ", 200) + "z):\n    pass\n"
	if got := declarationSignature([]byte(long), 4); len(got) > maxSignatureBytes {
		t.Errorf("signature is %d bytes, cap %d", len(got), maxSignatureBytes)
	}
	if got := declarationSignature([]byte("x"), 5); got != "" {
		t.Errorf("out-of-range offset gave %q", got)
	}
}

func stringsRepeat(s string, n int) string {
	out := ""
	for range n {
		out += s
	}
	return out
}
