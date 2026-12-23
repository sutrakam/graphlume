package parse

import (
	"testing"
)

func refsOf(t *testing.T, lang, path, src string) []string {
	t.Helper()
	res, err := NewRegistry().ForLanguage(lang).Parse(t.Context(), path, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range res.References {
		got = append(got, r.Kind+" "+r.Receiver+"|"+r.Name)
	}
	return got
}

func wantRefs(t *testing.T, got []string, want ...string) {
	t.Helper()
	have := map[string]bool{}
	for _, g := range got {
		have[g] = true
	}
	for _, w := range want {
		if !have[w] {
			t.Errorf("missing reference %q; have %q", w, got)
		}
	}
}

// A decorator written without parentheses is a call of its function, read for
// its receiver like any call.
func TestDecoratorWithoutParenthesesIsACall(t *testing.T) {
	wantRefs(t, refsOf(t, "python", "a.py", "import functools\n@functools.lru_cache\ndef f(): pass\n@log\ndef g(): pass\n"),
		"reference.call functools|lru_cache", "reference.call |log")
	wantRefs(t, refsOf(t, "typescript", "a.ts", "class Box {\n  @log\n  run() {}\n  @core.track\n  stop() {}\n}\n"),
		"reference.call |log", "reference.call core|track")
}

// An annotation or attribute names its type, and a method reference names its
// method without calling it.
func TestAnnotationsAndMethodReferences(t *testing.T) {
	wantRefs(t, refsOf(t, "java", "A.java", `class A {
  @Override
  public String toString() { return ""; }
  @SuppressWarnings("x")
  void run(java.util.List<String> xs) { xs.forEach(System.out::println); xs.stream().map(A::conv); xs.forEach(this::show); }
  static String conv(String s) { return s; }
  void show(String s) {}
}
`), "reference.type |Override", "reference.type |SuppressWarnings",
		"reference.call.capture System.out|println", "reference.call.capture A|conv", "reference.call.capture this|show")
	wantRefs(t, refsOf(t, "kotlin", "K.kt", `@Suppress("x")
class K {
  fun run(xs: List<String>) { xs.map(::conv); xs.map(String::length) }
  fun conv(s: String) = s
}
`), "reference.type |Suppress", "reference.call.capture |conv", "reference.call.capture String|length")
	wantRefs(t, refsOf(t, "c_sharp", "C.cs", "[Serializable]\nclass C {\n  [Obsolete(\"x\")]\n  void Run() {}\n}\n"),
		"reference.type |Serializable", "reference.type |Obsolete")
}
