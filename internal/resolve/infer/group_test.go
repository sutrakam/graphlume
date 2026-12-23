package infer

import (
	"reflect"
	"testing"
)

func TestIncrementalGroupPerLanguage(t *testing.T) {
	s := NewSpecs()
	cases := []struct{ path, want string }{
		{"src/p/A.java", "package:src/p"},
		{"src/p/K.kt", "package:src/p"},
		{"internal/x/a.go", "package:internal/x"},
		{"main.go", "package:."},
		{"app/util.py", "file:app/util.py"},
		{"web/a.ts", "file:web/a.ts"},
		{"x/A.cs", ""},
	}
	for _, c := range cases {
		if got := s.IncrementalGroup(c.path); got != c.want {
			t.Errorf("IncrementalGroup(%q) = %q, want %q", c.path, got, c.want)
		}
	}
	if !s.GroupsByNamespace("x/A.cs") || s.GroupsByNamespace("src/p/A.java") {
		t.Error("only C# groups by declared namespace")
	}
}

func TestDeclaredNamespaces(t *testing.T) {
	src := "using System;\n// namespace Not.This\nnamespace Shop.Orders\n{\n  namespace Inner { }\n}\nnamespace Shop.Billing;\n"
	got := DeclaredNamespaces(src)
	want := []string{"namespace:Shop.Billing", "namespace:Shop.Orders", "namespace:Shop.Orders.Inner"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DeclaredNamespaces = %v, want %v", got, want)
	}
	if got := DeclaredNamespaces("class A {}"); !reflect.DeepEqual(got, []string{"namespace:"}) {
		t.Errorf("a file with no namespace is in the global one: got %v", got)
	}
}
