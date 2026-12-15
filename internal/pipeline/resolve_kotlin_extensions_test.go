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

// `option().int()` calls an extension function of a receiver type the index
// does not record; `int` is written once for each receiver type, all in one
// file, so the file is the answer, and the call is not bound to a name that
// lives in two files.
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
	requireEdge(t, got, "use", "Convert.kt:int", model.ConfidenceMedium)
	requireEdge(t, got, "use", "restrictTo", model.ConfidenceHigh)
	for _, e := range got {
		if e.Src == "app/Use.kt:use" && (e.Dst == "app/PairA.kt:pair" || e.Dst == "app/PairB.kt:pair") {
			t.Errorf("pair is written in two files and the receiver is not known: %s -> %s", e.Src, e.Dst)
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
