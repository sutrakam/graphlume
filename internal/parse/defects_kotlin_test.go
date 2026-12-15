package parse

import (
	"strconv"
	"testing"
)

func TestKotlinBacktickedClassQualifiesItsMethods(t *testing.T) {
	res := parse(t, "a.kt", "internal class `-JsonUtf8Reader`(val s: String) : JsonReader() {\n  override fun peek(): Int = 1\n  fun other() {}\n}\n")
	got := map[string]string{}
	for _, s := range res.Symbols {
		got[s.Name] = s.FQN
	}
	for name, want := range map[string]string{
		"peek":  "a.kt:-JsonUtf8Reader.peek",
		"other": "a.kt:-JsonUtf8Reader.other",
	} {
		if got[name] != want {
			t.Errorf("%s has FQN %q, want %q (all: %v)", name, got[name], want, got)
		}
	}
}

func TestKotlinTopLevelPropertiesOwnTheirInitialiserCalls(t *testing.T) {
	src := `val NO_ANNOTATIONS = emptySet<Annotation>()
const val MAX = 10
var counter = start()
val (a, b) = Pair(1, 2)
class C { val member = make() }
`
	res := parse(t, "a.kt", src)
	var got []string
	for _, s := range res.Symbols {
		got = append(got, string(s.Kind)+" "+s.Name+" "+itoaRange(s.Range.Start.Line, s.Range.End.Line))
	}
	wantList(t, "symbols", got, []string{
		"constant NO_ANNOTATIONS 1-1", "constant MAX 2-2", "variable counter 3-3", "class C 5-5",
	})
	// Each initialiser call lies inside the range of a symbol, so it has a caller.
	for _, r := range res.References {
		if r.Name != "emptySet" && r.Name != "start" {
			continue
		}
		inside := false
		for _, s := range res.Symbols {
			if s.Range.Start.Line <= r.Range.Start.Line && r.Range.End.Line <= s.Range.End.Line {
				inside = true
			}
		}
		if !inside {
			t.Errorf("call %s at line %d has no enclosing symbol", r.Name, r.Range.Start.Line)
		}
	}
}

func itoaRange(a, b int) string { return strconv.Itoa(a) + "-" + strconv.Itoa(b) }

func TestKotlinAnonymousObjectMembersAreDropped(t *testing.T) {
	res := parse(t, "a.kt", `class Holder {
  fun make(): Runnable {
    return object : Runnable {
      override fun run() {}
      fun helper() {}
    }
  }
}
fun top() {
  val x = object : Comparable<Int> {
    override fun compareTo(other: Int): Int = 0
    inner class Named { fun kept() {} }
  }
}
`)
	var names []string
	for _, s := range res.Symbols {
		names = append(names, s.Name)
	}
	// A named class declared inside the anonymous object keeps its own members.
	wantList(t, "symbols", names, []string{"Holder", "make", "top", "Named", "kept"})
}

func TestKotlinSecondaryConstructor(t *testing.T) {
	res := parse(t, "person.kt", `class Person {
  constructor(name: String) {}
}
`)
	var got []string
	for _, s := range res.Symbols {
		got = append(got, string(s.Kind)+" "+s.Name)
	}
	wantList(t, "symbols", got, []string{
		"class Person",
		"method constructor",
	})
}

// A call on a value built where it is used is a call on that class:
// `Cmd().parse(x)` is made on Cmd. A call of a lower-case function, or of one
// whose result is used further, is a call on an expression.
func TestKotlinCallOnAConstructedValueIsMadeOnThatClass(t *testing.T) {
	src := `fun run() {
    Cmd().parse("a")
    app.Cmd<String>(1).go()
    make().skip()
    Cmd().first().other()
}
`
	res := parse(t, "a.kt", src)
	got := map[string]string{}
	for _, r := range res.References {
		if r.Kind == "reference.call" {
			got[r.Name] = r.Receiver + "/" + string(r.ReceiverKind)
		}
	}
	for name, want := range map[string]string{
		"parse": "Cmd/type", "go": "app.Cmd/type", "skip": "?/expr", "other": "?/expr",
	} {
		if got[name] != want {
			t.Errorf("%s: receiver %q, want %q (all: %v)", name, got[name], want, got)
		}
	}
}

// A type alias stores the type it stands for as its return type, and extends
// it: `typealias RawOption = NullableOption<String, String>` is a
// NullableOption. A function type names no type.
func TestKotlinTypeAliasStandsForItsTarget(t *testing.T) {
	res := parse(t, "a.kt", `typealias NullableOption<E, V> = OptionWithValues<E?, E, V>
typealias RawOption = NullableOption<String, String>
typealias Echo = (String) -> Unit
typealias Q = a.b.Foo
`)
	got := map[string]string{}
	for _, s := range res.Symbols {
		got[s.Name] = s.ReturnType
	}
	for name, want := range map[string]string{
		"NullableOption": "OptionWithValues", "RawOption": "NullableOption", "Echo": "", "Q": "a.b.Foo",
	} {
		if got[name] != want {
			t.Errorf("%s stands for %q, want %q (all: %v)", name, got[name], want, got)
		}
	}
	var supers []string
	for _, r := range res.References {
		if r.Kind == "reference.extends" {
			supers = append(supers, r.Name)
		}
	}
	wantList(t, "supertypes", supers, []string{"OptionWithValues", "NullableOption", "Foo"})
}

// A call made on a construction and itself called on (`C().withEnv().parse()`)
// is recorded at its own name, apart from the construction `C()` at the start
// of the chain, so that the call made on it can name it.
func TestKotlinChainLinkOnAConstructionHasItsOwnPosition(t *testing.T) {
	res := parse(t, "a.kt", "fun run() {\n    C().withEnv().parse(\"x\")\n}\n")
	at := map[string][2]int{}
	var parse Reference
	for _, r := range res.References {
		at[r.Name] = [2]int{r.Range.Start.Line, r.Range.Start.Col}
		if r.Name == "parse" {
			parse = r
		}
	}
	if at["withEnv"] == at["C"] {
		t.Fatalf("withEnv shares the position of C(): %v", at)
	}
	if got := [2]int{parse.Value.Line, parse.Value.Col}; got != at["withEnv"] {
		t.Errorf("parse is made on the call at %v, want withEnv at %v", got, at["withEnv"])
	}
}

// A value whose stated type is a type parameter is a value of its bound:
// `fun <T : Cmd> f(root: T) { root.reset() }` is a call on a Cmd. A
// parameter bounded by another is bounded by that one's bound; one with no
// bound is left as written.
func TestKotlinTypeParameterReceiverIsItsBound(t *testing.T) {
	res := parse(t, "a.kt", `fun <T : BaseCmd<T>, C : T, U> f(root: T, child: C, other: U) {
    root.reset()
    child.reset2()
    other.reset3()
}
`)
	got := map[string]string{}
	for _, r := range res.References {
		got[r.Name] = r.Receiver + "/" + string(r.ReceiverKind)
	}
	for name, want := range map[string]string{
		"reset": "BaseCmd/type", "reset2": "BaseCmd/type", "reset3": "U/type",
	} {
		if got[name] != want {
			t.Errorf("%s: receiver %q, want %q (all: %v)", name, got[name], want, got)
		}
	}
}
