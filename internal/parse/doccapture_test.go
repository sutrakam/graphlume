package parse

import (
	"strings"
	"testing"
)

func docOf(t *testing.T, path, src, name string) string {
	t.Helper()
	res := parse(t, path, src)
	for _, s := range res.Symbols {
		if s.Name == name {
			return s.Doc
		}
	}
	t.Fatalf("%s: no symbol %q", path, name)
	return ""
}

func TestDocCapturedGoTSPythonJava(t *testing.T) {
	cases := []struct{ path, src, name, want string }{
		{"a.go", "package a\n\n// Charge bills the card\n// once per order.\n//\n// More detail.\nfunc Charge() {}\n", "Charge", "Charge bills the card once per order."},
		{"a.ts", "/**\n * Loads the user.\n * Second line.\n *\n * @param id the id\n */\nexport function loadUser(id: string) {}\n", "loadUser", "Loads the user. Second line."},
		{"a.py", "def pay(x):\n    \"\"\"Pay the invoice.\n\n    Details here.\n    \"\"\"\n    return x\n", "pay", "Pay the invoice."},
		{"A.java", "class A {\n  /**\n   * Refunds a payment.\n   * @param id id\n   */\n  @Override\n  public void refund(String id) {}\n}\n", "refund", "Refunds a payment."},
	}
	for _, c := range cases {
		if got := docOf(t, c.path, c.src, c.name); got != c.want {
			t.Errorf("%s: doc = %q, want %q", c.path, got, c.want)
		}
	}
	long := "package a\n\n// " + strings.Repeat("word ", 100) + "\nfunc Long() {}\n"
	if got := docOf(t, "b.go", long, "Long"); len([]rune(got)) != maxDocChars {
		t.Errorf("long doc = %d chars, want %d", len([]rune(got)), maxDocChars)
	}
	if got := docOf(t, "c.go", "package a\n\nfunc Bare() {}\n", "Bare"); got != "" {
		t.Errorf("undocumented doc = %q", got)
	}
}

func TestRationaleCommentAttached(t *testing.T) {
	cases := []struct{ path, src, name, want string }{
		{"a.go", "package a\n\n// Charge bills.\nfunc Charge() {\n\t// WHY: retries double-bill, so we do not retry\n\tx := 1\n\t_ = x\n}\n\nfunc Other() {\n\t// plain comment\n}\n", "Charge", "WHY: retries double-bill, so we do not retry"},
		{"a.ts", "export function load() {\n  // HACK: upstream returns strings for ids\n  return 1;\n}\n", "load", "HACK: upstream returns strings for ids"},
		{"a.py", "def pay(x):\n    # IMPORTANT: amounts are in cents\n    return x\n", "pay", "IMPORTANT: amounts are in cents"},
	}
	for _, c := range cases {
		got := docOf(t, c.path, c.src, c.name)
		if !strings.Contains(got, c.want) {
			t.Errorf("%s: doc = %q, want it to contain %q", c.path, got, c.want)
		}
	}
	if got := docOf(t, "a.go", "package a\n\nfunc Other() {\n\t// plain comment\n}\n", "Other"); got != "" {
		t.Errorf("plain comment attached: %q", got)
	}
	// A comment inside a nested function belongs to the innermost symbol only.
	src := "function outer() {\n  function inner() {\n    // NOTE: inner only\n    return 1;\n  }\n  return inner;\n}\n"
	if got := docOf(t, "n.ts", src, "outer"); strings.Contains(got, "inner only") {
		t.Errorf("outer got inner's rationale: %q", got)
	}
	if got := docOf(t, "n.ts", src, "inner"); !strings.Contains(got, "NOTE: inner only") {
		t.Errorf("inner lost rationale: %q", got)
	}
}

func deprecatedOf(t *testing.T, path, src, name string) bool {
	t.Helper()
	res := parse(t, path, src)
	for _, s := range res.Symbols {
		if s.Name == name {
			return s.Deprecated
		}
	}
	t.Fatalf("%s: no symbol %q", path, name)
	return false
}

func TestDeprecatedMarkersPerLanguage(t *testing.T) {
	cases := []struct {
		path, src, name string
		want            bool
	}{
		{"a.go", "package a\n\n// Old does x.\n//\n// Deprecated: use New.\nfunc Old() {}\n\n// New does x.\nfunc New() {}\n", "Old", true},
		{"a.go", "package a\n\n// New does x.\nfunc New() {}\n", "New", false},
		{"A.java", "class A {\n  @Deprecated\n  public void old() {}\n  public void fresh() {}\n}\n", "old", true},
		{"A.java", "class A {\n  @Deprecated\n  public void old() {}\n  public void fresh() {}\n}\n", "fresh", false},
		{"a.ts", "/**\n * Loads.\n * @deprecated use loadV2\n */\nexport function load() {}\n\nexport function loadV2() {}\n", "load", true},
		{"a.ts", "/**\n * Loads.\n * @deprecated use loadV2\n */\nexport function load() {}\n\nexport function loadV2() {}\n", "loadV2", false},
		{"A.cs", "class A {\n  [Obsolete(\"use New\")]\n  public void Old() {}\n  public void New() {}\n}\n", "Old", true},
		{"A.cs", "class A {\n  [Obsolete(\"use New\")]\n  public void Old() {}\n  public void New() {}\n}\n", "New", false},
		{"a.rs", "#[deprecated(since = \"1.0\")]\npub fn old() {}\n\npub fn fresh() {}\n", "old", true},
		{"a.rs", "#[deprecated(since = \"1.0\")]\npub fn old() {}\n\npub fn fresh() {}\n", "fresh", false},
		{"a.py", "import warnings\n\n@warnings.deprecated(\"use new\")\ndef old():\n    pass\n\ndef fresh():\n    pass\n", "old", true},
		{"a.py", "import warnings\n\n@warnings.deprecated(\"use new\")\ndef old():\n    pass\n\ndef fresh():\n    pass\n", "fresh", false},
	}
	for _, c := range cases {
		if got := deprecatedOf(t, c.path, c.src, c.name); got != c.want {
			t.Errorf("%s %s: deprecated = %v, want %v", c.path, c.name, got, c.want)
		}
	}
}
