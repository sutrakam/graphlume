package parse

import (
	"context"
	"testing"
)

// TestTheDeclarationAfterALoneMacroIsKept: the grammar reads
// `LIB_NAMESPACE_BEGIN struct S { .. };` as a declaration of type
// LIB_NAMESPACE_BEGIN and reports no error, so nothing but the missing name
// says that S was lost.
func TestTheDeclarationAfterALoneMacroIsKept(t *testing.T) {
	for name, c := range map[string]struct{ lang, decl, want, kind string }{
		"struct":            {"cpp", "struct Cipher {\n  int id;\n};", "Cipher", "class"},
		"class with a base": {"cpp", "class Child final : public Base {\n  int id;\n};", "Child", "class"},
		"template class":    {"cpp", "template <typename T, typename U = std::vector<T>>\nclass Holder {\n public:\n  Holder() { n = 0; }\n  int n;\n};", "Holder", "class"},
		"exported class":    {"cpp", "class LIB_EXPORT Out {\n  int id;\n};", "Out", "class"},
		"enum class":        {"cpp", "enum class Way : int { kIn, kOut };", "Way", "class"},
		"union":             {"cpp", "union Bits {\n  int a;\n  float b;\n};", "Bits", "class"},
		"function":          {"cpp", "static int count(int a) {\n  return a;\n}", "count", "function"},
		"method":            {"cpp", "int Box::count(int a) const {\n  return a;\n}", "count", "method"},
		"template function": {"cpp", "template <typename T>\nT twice(T a) {\n  return a + a;\n}", "twice", "function"},
		"anonymous space":   {"cpp", "namespace {\nstruct Inner {\n  int a;\n};\n}", "Inner", "class"},
		"C struct":          {"c", "struct cipher {\n  int id;\n};", "cipher", "class"},
		"C function":        {"c", "static int count(int a) {\n  return a;\n}", "count", "function"},
	} {
		t.Run(name, func(t *testing.T) {
			src := "#include <a.h>\n\nLIB_NAMESPACE_BEGIN\n\n" + c.decl + "\n\nstruct After { int b; };\n\nLIB_NAMESPACE_END\n"
			res, err := cppParser(t, c.lang).Parse(context.Background(), "x."+c.lang, []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			names := kindsByName(res)
			if _, ok := names[c.want]; !ok {
				t.Errorf("%s is missing; got %v", c.want, names)
			}
			if _, ok := names["After"]; !ok {
				t.Errorf("After is missing; got %v", names)
			}
			for _, bad := range []string{"LIB_NAMESPACE_BEGIN", "LIB_NAMESPACE_END"} {
				if _, ok := names[bad]; ok {
					t.Errorf("%s is a symbol", bad)
				}
			}
		})
	}
}
