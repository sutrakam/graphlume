package pipeline

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

const kotlinExtensionFiles = `package app

interface ParameterHolder
class RawOption
class RawArgument

fun ParameterHolder.option(vararg names: String): RawOption = RawOption()
fun ParameterHolder.argument(): RawArgument = RawArgument()
`

// Code written in the body of a class declared inside a function runs when the
// function builds that class, and the function is what a reader and every
// other call graph names as its caller: `fun check() { class G : Cmd() { val x
// by option() } }` calls option from check.
func TestKotlinLocalClassBodyCodeIsTheEnclosingFunctionsCall(t *testing.T) {
	got := langEdges(t, map[string]string{
		"app/Holder.kt": kotlinExtensionFiles,
		"app/Cmd.kt":    "package app\n\nopen class Cmd : ParameterHolder\n",
		"app/CmdTest.kt": "package app\n\nclass CmdTest {\n" +
			"    fun localClass() {\n        class G : Cmd() {\n            val x by option()\n        }\n        G()\n    }\n\n" +
			"    fun plain() {\n        val c = Cmd()\n    }\n}\n",
	})
	requireEdge(t, got, "CmdTest.localClass", "option", model.ConfidenceHigh)
	// The class has no name outside the function, so the function is the only caller.
	for _, e := range got {
		if e.Src == "app/CmdTest.kt:G" && e.Dst == "app/Holder.kt:option" {
			t.Errorf("the local class G is also named as a caller of option: %+v", e)
		}
	}
	notTyped(t, got, "CmdTest.plain", "option")
}

// `option().int()` calls the extension function declared on the type option()
// returns: `int` is written once for each receiver type, and `pair` in two
// files, and the declared receiver type says which one each call reaches.
func TestKotlinExtensionOverloadsInOneFileAreBound(t *testing.T) {
	got := langEdges(t, map[string]string{
		"app/Holder.kt": kotlinExtensionFiles,
		"app/Convert.kt": "package app\n\n" +
			"fun RawOption.int(): RawOption = this\n" +
			"fun RawArgument.int(): RawArgument = this\n" +
			"fun RawOption.restrictTo(max: Int): RawOption = this\n",
		"app/PairA.kt": "package app\n\nfun RawOption.pair(): RawOption = this\n",
		"app/PairB.kt": "package app\n\nfun RawArgument.pair(): RawArgument = this\n",
		"app/Use.kt": "package app\n\nfun use(h: ParameterHolder) {\n" +
			"    val a = h.option().int()\n    val b = h.option().restrictTo(3)\n    val c = h.argument().pair()\n}\n",
	})
	requireEdge(t, got, "use", "Convert.kt:int", model.ConfidenceHigh)
	requireEdge(t, got, "use", "restrictTo", model.ConfidenceHigh)
	requireEdge(t, got, "app/Use.kt:use", "app/PairB.kt:pair", model.ConfidenceHigh)
	for _, e := range got {
		if e.Src == "app/Use.kt:use" && e.Dst == "app/PairA.kt:pair" {
			t.Errorf("pair is called on a RawArgument, not a RawOption: %s -> %s (%s)", e.Src, e.Dst, e.Reason)
		}
	}
}

// `C().parse("x")` on a class whose ancestors have an extension `parse`
// written beside them reaches the nearest one, as the language picks the most
// specific receiver; an object elsewhere has a member of the same name, which
// is no reason to leave the call unbound, and a class that descends from
// neither is not bound to either.
func TestKotlinExtensionOfAnAncestorIsFoundThroughTheHierarchy(t *testing.T) {
	got := langEdges(t, map[string]string{
		"app/Cmd.kt":     "package app\n\nopen class Cmd\n\nfun Cmd.parse(argv: List<String>) {}\n",
		"app/TestCmd.kt": "package app\n\nopen class TestCmd : Cmd()\n\nfun <T : TestCmd> T.parse(argv: String): T = this\n",
		"app/Parser.kt":  "package app\n\nobject Parser {\n    fun parse(x: Int) {}\n}\n",
		"app/Other.kt":   "package app\n\nclass Other\n",
		"app/Use.kt": "package app\n\nfun check() {\n    class C : TestCmd()\n    C().parse(\"x\")\n}\n\n" +
			"fun unrelated() {\n    Other().parse(\"x\")\n}\n",
	})
	requireEdge(t, got, "app/Use.kt:check", "app/TestCmd.kt:parse", model.ConfidenceMedium)
	for _, e := range got {
		if e.Src == "app/Use.kt:unrelated" && (e.Dst == "app/TestCmd.kt:parse" || e.Dst == "app/Cmd.kt:parse") {
			t.Errorf("Other descends from neither class: %s -> %s", e.Src, e.Dst)
		}
	}
}

// A type alias is the type it stands for: `argument()` returns a RawArgument,
// an alias of ProcessedArgument, so `argument().pair()` reaches the pair
// declared on ProcessedArgument and not the one on NullableOption; and
// `option().default(1)` reaches the default declared on NullableOption, which
// RawOption is an alias of in turn.
func TestKotlinExtensionOnTheTypeAnAliasStandsFor(t *testing.T) {
	got := langEdges(t, map[string]string{
		"app/Arg.kt": "package app\n\ninterface ProcessedArgument<A, V>\ntypealias RawArgument = ProcessedArgument<String, String>\n\n" +
			"fun ParameterHolder.argument(): RawArgument = TODO()\n" +
			"fun <T : Any> ProcessedArgument<T, T>.pair(): ProcessedArgument<T, T> = TODO()\n" +
			"fun <T : Any> ProcessedArgument<T, T>.default(v: T): ProcessedArgument<T, T> = TODO()\n",
		"app/Opt.kt": "package app\n\ninterface ParameterHolder\nclass OptionWithValues<A, E, V>\n" +
			"typealias NullableOption<E, V> = OptionWithValues<E?, E, V>\ntypealias RawOption = NullableOption<String, String>\n\n" +
			"fun ParameterHolder.option(): RawOption = TODO()\n" +
			"fun <T> NullableOption<T, T>.pair(): NullableOption<T, T> = TODO()\n" +
			"fun <T : Any> NullableOption<T, T>.default(v: T): OptionWithValues<T, T, T> = TODO()\n",
		"app/Use.kt": "package app\n\nfun use(h: ParameterHolder) {\n" +
			"    val a = h.argument().pair()\n    val b = h.option().default(\"x\")\n}\n",
	})
	requireEdge(t, got, "app/Use.kt:use", "app/Arg.kt:pair", model.ConfidenceHigh)
	requireEdge(t, got, "app/Use.kt:use", "app/Opt.kt:default", model.ConfidenceHigh)
	for _, e := range got {
		if e.Src == "app/Use.kt:use" && (e.Dst == "app/Opt.kt:pair" || e.Dst == "app/Arg.kt:default") {
			t.Errorf("bound to the extension of the other type: %s -> %s (%s)", e.Src, e.Dst, e.Reason)
		}
	}
}

// A call on a value of a class reaches the extension declared on an ancestor
// of it, at high: `c.option()` where c is a TestCmd and option extends the
// interface its base class implements.
func TestKotlinExtensionOfAnAncestorTypeIsHigh(t *testing.T) {
	got := langEdges(t, map[string]string{
		"app/Holder.kt": "package app\n\ninterface ParameterHolder\nopen class Base : ParameterHolder\n\n" +
			"fun ParameterHolder.option(name: String): Int = 1\n",
		"app/Other.kt":   "package app\n\ninterface Group\nfun Group.option(name: String): Int = 2\n",
		"app/TestCmd.kt": "package app\n\nopen class TestCmd : Base()\n",
		"app/UseTest.kt": "package app\n\nclass UseTest {\n    private val c = TestCmd()\n\n    fun check() {\n        c.option(\"-x\")\n    }\n}\n",
	})
	requireEdge(t, got, "UseTest.check", "app/Holder.kt:option", model.ConfidenceHigh)
	notTyped(t, got, "UseTest.check", "app/Other.kt:option")
}

// An extension that returns its receiver (`fun <T : Cmd> T.withEnv(): T`)
// gives the next call of a chain the receiver's own type: `C().withEnv().parse()`
// is a call on a C, which reaches the parse declared on C's base class.
func TestKotlinExtensionReturningItsReceiverKeepsTheType(t *testing.T) {
	got := langEdges(t, map[string]string{
		"app/Cmd.kt":     "package app\n\nopen class Cmd\n\nfun Cmd.parse(argv: List<String>) {}\n\nfun <T : Cmd> T.withEnv(): T = this\n",
		"app/TestCmd.kt": "package app\n\nopen class TestCmd : Cmd()\n\nfun <T : TestCmd> T.parse(argv: String): T = this\n",
		"app/Use.kt":     "package app\n\nfun check() {\n    class C : TestCmd()\n    C().withEnv().parse(\"x\")\n}\n",
	})
	requireEdge(t, got, "app/Use.kt:check", "app/Cmd.kt:withEnv", model.ConfidenceHigh)
	requireEdge(t, got, "app/Use.kt:check", "app/TestCmd.kt:parse", model.ConfidenceHigh)
	notTyped(t, got, "app/Use.kt:check", "app/Cmd.kt:parse")
}

// In the body of an extension function the receiver is `this`, and a bare
// call reaches its members and the extensions declared on its type:
// `fun Context.registerCloseable() { callOnClose() }`.
func TestKotlinBareCallInAnExtensionReachesTheReceiver(t *testing.T) {
	got := langEdges(t, map[string]string{
		"app/Context.kt": "package app\n\nclass Context {\n    fun callOnClose(f: () -> Unit) {}\n}\n\n" +
			"fun Context.registerCloseable() {\n    callOnClose { }\n}\n",
		"app/Other.kt": "package app\n\nclass Other {\n    fun callOnClose(f: () -> Unit) {}\n}\n",
		"app/Cmds.kt": "package app\n\nclass Suspending\nclass Plain\n\n" +
			"fun Suspending.run2(argv: String) { run2(listOf(argv)) }\nfun Suspending.run2(argv: List<String>) {}\n",
		"app/Plain.kt": "package app\n\nfun Plain.run2(argv: List<String>) {}\n",
	})
	requireEdge(t, got, "app/Context.kt:registerCloseable", "Context.callOnClose", model.ConfidenceHigh)
	notTyped(t, got, "app/Context.kt:registerCloseable", "Other.callOnClose")
	requireEdge(t, got, "app/Cmds.kt:run2", "app/Cmds.kt:run2", model.ConfidenceLow)
	notTyped(t, got, "app/Cmds.kt:run2", "app/Plain.kt:run2")
}

// A value whose type is a type parameter is a value of the type that bounds
// it: `fun <T : Cmd> parseArgv(root: T) { root.reset() }` calls Cmd.reset.
func TestKotlinTypeParameterReceiverIsItsBound(t *testing.T) {
	got := langEdges(t, map[string]string{
		"app/Cmd.kt":   "package app\n\nopen class Cmd {\n    fun reset() {}\n}\n",
		"app/Other.kt": "package app\n\nclass Other {\n    fun reset() {}\n}\n",
		"app/Use.kt":   "package app\n\nfun <T : Cmd> parseArgv(root: T) {\n    root.reset()\n}\n",
	})
	requireEdge(t, got, "app/Use.kt:parseArgv", "Cmd.reset", model.ConfidenceHigh)
	notTyped(t, got, "app/Use.kt:parseArgv", "Other.reset")
}

// A call on a Kotlin `object` by its name reaches the object's member, the
// object identified by the file's import of it: another type declaring a
// member of the same name is not what the call reaches.
func TestKotlinCallOnAnObjectReachesItsMember(t *testing.T) {
	got := langEdges(t, map[string]string{
		"app/parsers/Parser.kt": "package app.parsers\n\nobject CommandLineParser {\n    fun tokenize(s: String): List<String> = listOf(s)\n}\n",
		"app/other/Lexer.kt":    "package app.other\n\nclass Lexer {\n    fun tokenize(s: String): List<String> = listOf(s)\n}\n",
		"app/Use.kt":            "package app\n\nimport app.parsers.CommandLineParser\n\nfun run(s: String) {\n    CommandLineParser.tokenize(s)\n}\n",
	})
	requireEdge(t, got, "app/Use.kt:run", "CommandLineParser.tokenize", model.ConfidenceHigh)
	notTyped(t, got, "app/Use.kt:run", "Lexer.tokenize")
}

// Along a chain of aliases the extension declared on the nearest type wins:
// in `fun RawOption.boolean()` a bare convert is the one on NullableOption
// (RawOption's target), not the one on OptionWithValues that NullableOption
// stands for in turn.
func TestKotlinNearestAliasExtensionWins(t *testing.T) {
	got := langEdges(t, map[string]string{
		"app/Opt.kt": "package app\n\nclass OptionWithValues<A, E, V>\n" +
			"typealias NullableOption<E, V> = OptionWithValues<E?, E, V>\ntypealias RawOption = NullableOption<String, String>\n",
		"app/Convert.kt": "package app\n\nfun <I : Any, V : Any> NullableOption<I, I>.convert(f: (I) -> V): NullableOption<V, V> = TODO()\n",
		"app/Flag.kt":    "package app\n\nfun <O> OptionWithValues<Boolean, Boolean, Boolean>.convert(f: (Boolean) -> O): OptionWithValues<O, O, O> = TODO()\n",
		"app/Bool.kt":    "package app\n\nfun RawOption.boolean(): NullableOption<Boolean, Boolean> = convert { it == \"true\" }\n",
	})
	requireEdge(t, got, "app/Bool.kt:boolean", "app/Convert.kt:convert", model.ConfidenceHigh)
	notTyped(t, got, "app/Bool.kt:boolean", "app/Flag.kt:convert")
}
