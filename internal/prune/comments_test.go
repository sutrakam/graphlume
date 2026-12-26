package prune

import "testing"

func TestShortenComments(t *testing.T) {
	for _, c := range []struct {
		name, path, in, want string
		cut                  int
	}{
		{"a run of line comments", "a.go",
			"// Charge takes money.\n//\n// It retries twice.\nfunc Charge() {}\n",
			"// Charge takes money. …\nfunc Charge() {}\n", 1},
		{"one line stays as it is", "a.go", "// Charge takes money.\nfunc Charge() {}\n", "// Charge takes money.\nfunc Charge() {}\n", 0},
		{"indented", "a.go", "type T struct {\n\t// A is one.\n\t// Never two.\n\tA int\n}\n", "type T struct {\n\t// A is one. …\n\tA int\n}\n", 1},
		{"what a tool acts on is kept", "a.go",
			"// F is f.\n// More.\n//\n// Deprecated: use G.\n//\n//go:noinline\nfunc F()\n",
			"// F is f. …\n// Deprecated: use G.\n//go:noinline\nfunc F()\n", 1},
		{"a rule above the text", "a.ts", "//////////\n// Parsing\n// and more\nlet a = 1\n", "// Parsing …\nlet a = 1\n", 1},
		{"a doc block", "a.ts",
			"  /**\n   * Adds.\n   * @param a one\n   * @deprecated use sum\n   */\n  add(a: number) {}\n",
			"  /** Adds. …\n  @deprecated use sum */\n  add(a: number) {}\n", 1},
		{"a block that opens with text", "a.java", "/* License one\n   two */\nclass A {}\n", "/* License one … */\nclass A {}\n", 1},
		{"code after a block", "a.c", "/* one\n two */ int x;\n", "/* one\n two */ int x;\n", 0},
		{"a comment inside a raw string", "a.go", "const s = `\n// one\n// two\n`\n", "const s = `\n// one\n// two\n`\n", 0},
		{"a backtick inside a string", "a.go", "const s = \"`\"\n// one\n// two\n", "const s = \"`\"\n// one …\n", 1},
		{"a backtick inside a comment", "a.go", "x := 1 // a ` b\n// one\n// two\n", "x := 1 // a ` b\n// one …\n", 1},
		{"a lifetime", "a.rs", "fn f<'a>(x: &'a str) {}\n/// one\n/// two\nfn g() {}\n", "fn f<'a>(x: &'a str) {}\n/// one …\nfn g() {}\n", 1},
		{"python", "a.py",
			"# one\n# two\ndef f():\n    \"\"\"Adds.\n\n    Args: none.\n    \"\"\"\n    ...\n",
			"# one …\ndef f():\n    \"\"\"Adds. …\"\"\"\n    ...\n", 2},
		{"python text that is not a docstring", "a.py", "S = \"\"\"\n# one\n# two\n\"\"\"\n", "S = \"\"\"\n# one\n# two\n\"\"\"\n", 0},
		{"an unclosed block", "a.go", "/* one\ntwo\n", "/* one\ntwo\n", 0},
		{"Markdown is content", "a.md", "// one\n// two\n", "// one\n// two\n", 0},
		{"empty", "a.go", "", "", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, cut := ShortenComments(c.path, []byte(c.in))
			if string(got) != c.want || cut != c.cut {
				t.Errorf("cut %d:\n%s\nwant %d:\n%s", cut, got, c.cut, c.want)
			}
		})
	}
}
