package parse

import (
	"strings"
	"testing"
)

// csCalls lists the plain call references of a parse, as refRows prints them.
func csCalls(res *Result) []string {
	var out []string
	for _, r := range refRows(res) {
		if strings.HasPrefix(r, "reference.call ") {
			out = append(out, r)
		}
	}
	return out
}

// A generic method call written as a variable's initializer with one plain
// type argument was read by the grammar as `(Build < Options) > (args)`, and
// its arguments could not be counted. Each one is a call (commandline: 42
// calls of a test helper in one file, and every `var r =
// sut.ParseArguments<Options>(args)`). From gotreesitter v0.59 the runtime
// reads it as the generic invocation it is, so its arguments are counted too.
func TestCSharpGenericCallReadAsComparisonsIsACall(t *testing.T) {
	res := parse(t, "a.cs", `class A
{
    void M()
    {
        var a = InvokeBuild<Simple_Options>(new[] { "x", "y" });
        var b = sut.ParseArguments<Simple_Options>(values);
        var c = InvokeBuild<Simple_Options>(arguments, autoVersion: false);
        var d = Make<int>(1);
        var e = x < y;
        var f = (p < q) == (r > s);
    }
}
`)
	wantList(t, "calls", csCalls(res), []string{
		"reference.call InvokeBuild recv=/bare args=1",
		"reference.call InvokeBuild recv=/bare args=2",
		"reference.call Make recv=/bare args=1",
		"reference.call ParseArguments recv=sut/name args=1",
	})
}

// `new HelpText { X = 1 }.AddOptions(o)` is a call on the value constructed,
// whose type the construction names. No query pattern took a member call on a
// construction, so the call had no reference at all.
func TestCSharpCallOnAConstructionIsOnItsType(t *testing.T) {
	res := parse(t, "a.cs", `class A
{
    void M()
    {
        var a = new HelpText { AddDashesToOption = true }.AddOptions(options);
        var b = new Box<int>(2).Run();
    }
}
`)
	wantList(t, "calls", csCalls(res), []string{
		"reference.call AddOptions recv=HelpText/type args=1",
		"reference.call Run recv=Box/type args=0",
	})
}

// A property states its type, which is recorded as a method's return type is,
// so a call on `Parser.Default` can be typed by it.
func TestCSharpPropertyRecordsItsType(t *testing.T) {
	res := parse(t, "a.cs", `class Parser
{
    public static Parser Default { get { return null; } }
    public static Parser Other => null;
    public string Name { get; set; }
}
`)
	var got []string
	for _, s := range res.Symbols {
		if s.Kind == "field" {
			got = append(got, s.Name+":"+s.ReturnType)
		}
	}
	wantList(t, "properties", got, []string{"Default:Parser", "Other:Parser", "Name:"})
}

// A group that holds only a modifier is masked, keeping the modifier: the
// pure-Go runtime read CSharpx's Maybe.cs, written this way, as its namespace
// alone, with no error node or with one at the end of the file.
func TestCSharpModifierOnlyConditionalKeepsTheDeclarations(t *testing.T) {
	res := parse(t, "a.cs", `namespace CSharpx
{
    #region Maybe Type
#if !CSX_MAYBE_INTERNAL
    public
#endif
    enum MaybeType
    {
    }
    /// </summary>
#if !CSX_MAYBE_INTERNAL
    public
#endif
    abstract class Maybe<T>
    {
        protected Maybe(MaybeType tag)
        {
        }
}}}}}
`)
	for _, want := range []string{"MaybeType", "Maybe"} {
		found := false
		for _, s := range res.Symbols {
			if s.Name == want && s.Kind == "class" {
				found = true
			}
		}
		if !found {
			t.Errorf("class %s not extracted; symbols %v", want, symbolNames(res))
		}
	}
}

// A call on a receiver written with type arguments is marked, so the resolver
// can tell `Policy<int>.Handle()` from `Policy.Handle()`: the receiver text
// keeps no arguments.
func TestCSharpReceiverWithTypeArguments(t *testing.T) {
	res := parse(t, "a.cs", `class A
{
    void M()
    {
        Policy<int>.Handle<E>();
        Policy.Handle<E>();
        Make<int>().Run();
    }
}
`)
	got := map[string]bool{}
	for _, r := range res.References {
		if r.Kind == "reference.call" {
			got[r.Name+"@"+itoa(r.Range.Start.Line)] = r.ReceiverGeneric
		}
	}
	want := map[string]bool{"Handle@5": true, "Handle@6": false, "Run@7": false}
	for k, v := range want {
		if g, ok := got[k]; !ok || g != v {
			t.Errorf("%s: ReceiverGeneric = %v (present %v), want %v", k, g, ok, v)
		}
	}
}
