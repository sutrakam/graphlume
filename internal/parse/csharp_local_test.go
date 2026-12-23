package parse

import (
	"sort"
	"strings"
	"testing"
)

// TestCSharpLocalFunctionsAreDefinitions: a C# local function is a function
// local to the member it is written in, qualified with the `<locals>` marker
// every language's nested functions carry, so a bare call inside that member
// binds to it and one in another member does not.
func TestCSharpLocalFunctionsAreDefinitions(t *testing.T) {
	_, res := shapeOf(t, "A.cs", `namespace N;
public class A
{
    public A()
    {
        Seal();
        void Seal()
        {
            Helper(1);
            int Helper(int x) => x;
        }
    }
    public void Run()
    {
        Go<int>();
        static void Go<T>() { }
    }
}
`)
	var got []string
	for _, s := range res.Symbols {
		if s.Kind == "function" {
			got = append(got, strings.TrimPrefix(s.FQN, "A.cs:"))
		}
	}
	sort.Strings(got)
	want := []string{"A.A.<locals>.Seal", "A.A.<locals>.Seal.<locals>.Helper", "A.Run.<locals>.Go"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("local functions %v, want %v", got, want)
	}
}

// TestCSharpDefinitionUnderIfIsConditional: a C# definition written inside an
// `#if` branch is flagged conditional, as a C one is; one outside is not.
func TestCSharpDefinitionUnderIfIsConditional(t *testing.T) {
	_, res := shapeOf(t, "I.cs", `namespace N
{
#if NET40
    internal static class IntrospectionExtensions
    {
        public static Type GetTypeInfo(this Type type) { return type; }
    }
#endif
    internal static class Other
    {
        public static int Plain(this int x) => x;
    }
}
`)
	got := map[string]bool{}
	for _, s := range res.Symbols {
		got[s.Name] = s.Conditional
	}
	if !got["GetTypeInfo"] || got["Plain"] {
		t.Errorf("conditional flags %v, want GetTypeInfo only", got)
	}
}
