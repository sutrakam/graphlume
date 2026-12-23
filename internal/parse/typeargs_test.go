package parse

import (
	"strings"
	"testing"
)

// typeArgsOf returns the TypeArgs of every reference named name whose kind
// contains kindPart, in source order.
func typeArgsOf(res *Result, name, kindPart string) []string {
	var out []string
	for _, r := range res.References {
		if r.Name == name && strings.Contains(r.Kind, kindPart) {
			out = append(out, r.TypeArgs)
		}
	}
	return out
}

// TestGenericTypeArgumentsKeptOnReferences pins the parser half of GX11: the
// generic arguments of a supertype clause and of a stated receiver type
// survive onto the reference, canonical ("A,B"), and a reference written
// without arguments records none (unknown, not "no arguments").
func TestGenericTypeArgumentsKeptOnReferences(t *testing.T) {
	cases := []struct {
		name, file, src string
		iface, method   string
		wantImpl        string
		wantCall        string
	}{
		{
			name: "java", file: "Repo.java",
			src: `class OrderRepo implements Repo<Order>, Closeable {
  void run(Repo<User> users) {
    users.save(null);
  }
}`,
			iface: "Repo", method: "save", wantImpl: "Order", wantCall: "User",
		},
		{
			name: "csharp", file: "Repo.cs",
			src: `class OrderRepo : IRepo<Order, int>, IDisposable {
  void Run(IRepo<User, long> users) {
    users.Save(null);
  }
}`,
			iface: "IRepo", method: "Save", wantImpl: "Order,int", wantCall: "User,long",
		},
		{
			name: "typescript", file: "repo.ts",
			src: `class OrderRepo implements Repo< string > {
  run(users: Repo<number>) {
    users.save(1);
  }
}`,
			iface: "Repo", method: "save", wantImpl: "string", wantCall: "number",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := parse(t, tc.file, tc.src)
			var impl []string
			for _, r := range res.References {
				if r.Name == tc.iface && isSupertypeRef(r.Kind) {
					impl = append(impl, r.TypeArgs)
				}
			}
			if len(impl) != 1 || impl[0] != tc.wantImpl {
				t.Errorf("supertype %s type args = %q, want [%q]", tc.iface, impl, tc.wantImpl)
			}
			for _, r := range res.References {
				if isSupertypeRef(r.Kind) && r.Name != tc.iface && r.TypeArgs != "" {
					t.Errorf("non-generic supertype %s records type args %q", r.Name, r.TypeArgs)
				}
			}
			if got := typeArgsOf(res, tc.method, "call"); len(got) != 1 || got[0] != tc.wantCall {
				t.Errorf("call %s type args = %q, want [%q]", tc.method, got, tc.wantCall)
			}
		})
	}
}

func TestCanonicalTypeArguments(t *testing.T) {
	cases := map[string]string{
		"Repo<User>":                     "User",
		"Repo< Map<String, List<Foo>> >": "Map<String,List<Foo>>",
		"Repo<A ,B>":                     "A,B",
		"Repo":                           "",
		"Repo<A":                         "",
		"Repo<>":                         "",
	}
	for in, want := range cases {
		if got := typeArgumentsOf(in); got != want {
			t.Errorf("typeArgumentsOf(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestTypeParametersAreNotConcreteArguments: a type parameter of the
// enclosing type or method, whatever it is named, is recorded as "?" (not
// concrete), so `CrudRepository<T, ID>` written inside `BaseService<T, ID>`
// never reads as two declared types that rule an implementation out.
func TestTypeParametersAreNotConcreteArguments(t *testing.T) {
	cases := []struct {
		name, file, src string
		iface, method   string
		wantImpl        string
		wantCall        string
	}{
		{
			name: "java", file: "Base.java",
			src: `class JpaRepo<Entity> implements Repo<Entity> {
  CrudRepository<Entity, ID> repo;
  void f() {
    repo.save(null);
  }
}
class Other<ID> {}`,
			iface: "Repo", method: "save", wantImpl: "?", wantCall: "?,?",
		},
		{
			name: "csharp", file: "Base.cs",
			src: `class JpaRepo<Entity, ID> : IRepo<Entity, List<ID>> {
  void Run(IRepo<Entity, ID> users) {
    users.Save(null);
  }
}`,
			iface: "IRepo", method: "Save", wantImpl: "?,List<?>", wantCall: "?,?",
		},
		{
			name: "typescript", file: "base.ts",
			src: `class JpaRepo<Entity> implements Repo<Entity> {
  run<Key>(users: Repo<Key>) {
    users.save(1);
  }
}`,
			iface: "Repo", method: "save", wantImpl: "?", wantCall: "?",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := parse(t, tc.file, tc.src)
			var impl []string
			for _, r := range res.References {
				if r.Name == tc.iface && isSupertypeRef(r.Kind) {
					impl = append(impl, r.TypeArgs)
				}
			}
			if len(impl) != 1 || impl[0] != tc.wantImpl {
				t.Errorf("supertype %s type args = %q, want [%q]", tc.iface, impl, tc.wantImpl)
			}
			if got := typeArgsOf(res, tc.method, "call"); len(got) != 1 || got[0] != tc.wantCall {
				t.Errorf("call %s type args = %q, want [%q]", tc.method, got, tc.wantCall)
			}
		})
	}
}
