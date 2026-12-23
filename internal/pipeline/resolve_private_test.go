package pipeline

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestPrivateMemberIsNotInherited checks that a call in a subclass never binds
// to a private method of its base class (migration 0001,
// internal/resolve/infer/inherited.go). Private members are not inherited, so
// `m()` in `Impl extends Base implements I` reaches the interface's default
// `m`, and never the base class's own helper, which the "an implementation
// beats a declaration" rule would prefer.
func TestPrivateMemberIsNotInherited(t *testing.T) {
	atLeastLow := model.ConfidenceLow
	t.Run("java", func(t *testing.T) {
		got := langEdges(t, map[string]string{
			"Base.java": "abstract class Base {\n    private void m() {}\n    public abstract void p();\n    static void q() {}\n}\n",
			"I.java":    "interface I {\n    default void m() {}\n    default void p() {}\n    default void q() {}\n}\n",
			"Impl.java": "class Impl extends Base implements I {\n    public void p() {}\n    void t() {\n        m();\n        p();\n        q();\n    }\n}\n",
		})
		forbidEdge(t, got, "Impl.java:Impl.t", "Base.java:Base.m")
		requireEdge(t, got, "Impl.java:Impl.t", "I.java:I.m", atLeastLow)
		requireEdge(t, got, "Impl.java:Impl.t", "Impl.java:Impl.p", atLeastLow)
		// A non-private class member still beats the interface's default.
		requireEdge(t, got, "Impl.java:Impl.t", "Base.java:Base.q", atLeastLow)
	})
	t.Run("c_sharp", func(t *testing.T) {
		got := langEdges(t, map[string]string{
			"a.cs": `interface I {
    void M();
}
class Base {
    private void M() {}
    public void K() {}
}
class Impl : Base, I {
    void I.M() {}
    void T() {
        M();
        K();
    }
}
class Impl2 : Base, I {
    public void M() {}
    void T() { M(); }
}
class U {
    void u(Impl2 x, I y) {
        x.M();
        y.M();
    }
}
`})
		// `void I.M()` is reached through an I, never by a plain `M()`; and
		// Base.M is private, so neither is bound. The explicit member's
		// qualified name is Impl.M (its own name is I.M), which is what the
		// assertions below name.
		forbidEdge(t, got, "a.cs:Impl.T", "a.cs:Impl.M")
		forbidEdge(t, got, "a.cs:Impl.T", "a.cs:Base.M")
		requireEdge(t, got, "a.cs:Impl.T", "a.cs:Base.K", atLeastLow)
		requireEdge(t, got, "a.cs:Impl2.T", "a.cs:Impl2.M", atLeastLow)
		requireEdge(t, got, "a.cs:U.u", "a.cs:Impl2.M", atLeastLow)
		forbidEdge(t, got, "a.cs:U.u", "a.cs:Impl.M")
	})
}

// TestPhpTraitMethodOverridesInherited checks the order PHP looks a method up
// in: the class's own, then its traits', then the parent's. `use T` is
// recorded as an EXTENDS edge from the class, as the parent is, so the
// ancestor walk met T and B at one level and took the parent's.
func TestPhpTraitMethodOverridesInherited(t *testing.T) {
	atLeastLow := model.ConfidenceLow
	got := langEdges(t, map[string]string{
		"a.php": `<?php
interface I {
    public function m();
    public function n();
}
trait T {
    public function m() { return 1; }
}
class B {
    public function m() { return 2; }
    private function n() { return 3; }
    public function k() { return 4; }
}
class C extends B implements I {
    use T;
    public function n() { return 5; }
    public function t() {
        $this->m();
        $this->n();
        $this->k();
    }
}
function f(C $c) {
    $c->m();
    $c->n();
}
`})
	forbidEdge(t, got, "a.php:C.t", "a.php:B.m")
	forbidEdge(t, got, "a.php:C.t", "a.php:I.m")
	forbidEdge(t, got, "a.php:f", "a.php:B.m")
	forbidEdge(t, got, "a.php:f", "a.php:I.m")
	forbidEdge(t, got, "a.php:C.t", "a.php:B.n")
	requireEdge(t, got, "a.php:C.t", "a.php:T.m", atLeastLow)
	requireEdge(t, got, "a.php:C.t", "a.php:C.n", atLeastLow)
	requireEdge(t, got, "a.php:C.t", "a.php:B.k", atLeastLow)
	requireEdge(t, got, "a.php:f", "a.php:T.m", atLeastLow)
	requireEdge(t, got, "a.php:f", "a.php:C.n", atLeastLow)
}

// TestCStaticFunctionStaysInItsFile checks that a C `static` function is never
// the target of a call from another translation unit: with a.c and b.c each
// holding `static int util()`, an `extern int util(int)` and a call in e.c
// reaches neither. The exception is a function a header defines, which each
// includer has its own copy of.
func TestCStaticFunctionStaysInItsFile(t *testing.T) {
	atLeastLow := model.ConfidenceLow
	got := langEdges(t, map[string]string{
		"a.h": "void pub(void);\n",
		"a.c": "#include \"a.h\"\nstatic int util(int x){ return x; }\nvoid pub(void){ util(1); }\n",
		"b.c": "#include \"a.h\"\nstatic int util(int x){ return x+1; }\nvoid other(void){ util(2); }\n",
		"e.c": "#include \"a.h\"\nextern int util(int x);\nvoid e(void){ util(3); pub(); }\n",
		"f.c": "void f(void){ util(4); }\n",
		"h.h": "static inline int util(int x){ return x; }\n",
		"h.c": "#include \"h.h\"\nvoid hh(void){ util(6); }\n",
	})
	requireEdge(t, got, "a.c:pub", "a.c:util", atLeastLow)
	requireEdge(t, got, "b.c:other", "b.c:util", atLeastLow)
	requireEdge(t, got, "e.c:e", "a.c:pub", atLeastLow)
	requireEdge(t, got, "h.c:hh", "h.h:util", atLeastLow)
	forbidEdge(t, got, "e.c:e", "a.c:util")
	forbidEdge(t, got, "e.c:e", "b.c:util")
	forbidEdge(t, got, "f.c:f", "a.c:util")
	forbidEdge(t, got, "f.c:f", "b.c:util")
	forbidEdge(t, got, "a.c:pub", "b.c:util")
	forbidEdge(t, got, "b.c:other", "a.c:util")
	forbidEdge(t, got, "h.c:hh", "a.c:util")
	forbidEdge(t, got, "h.c:hh", "b.c:util")
}

// TestCStaticFunctionOfAnIncludedSourceFile checks the one way another file
// reaches a `static` function: `#include "dict.c"` pastes dict.c into the
// includer's translation unit, so its static functions are the includer's own.
// A file that does not include it still reaches none of them.
func TestCStaticFunctionOfAnIncludedSourceFile(t *testing.T) {
	high := model.ConfidenceHigh
	got := langEdges(t, map[string]string{
		"dict.h":      "typedef struct dict dict;\nstatic void dictRelease(dict *d);\n",
		"dict.c":      "#include \"dict.h\"\nstatic void dictRelease(dict *d){ (void)d; }\n",
		"async.c":     "#include \"dict.c\"\nvoid freeAll(dict *d){ dictRelease(d); }\n",
		"sub/inner.c": "static int helper(int x){ return x; }\n",
		"sub/outer.c": "#include \"inner.c\"\nint outer(void){ return helper(1); }\n",
		"other.c":     "#include \"dict.h\"\nvoid other(dict *d){ dictRelease(d); helper(2); }\n",
	})
	requireEdge(t, got, "async.c:freeAll", "dict.c:dictRelease", high)
	requireEdge(t, got, "sub/outer.c:outer", "sub/inner.c:helper", high)
	forbidEdge(t, got, "other.c:other", "dict.c:dictRelease")
	forbidEdge(t, got, "other.c:other", "sub/inner.c:helper")
}

// TestCStaticFunctionOfASourceFileAHeaderIncludes checks the same through a
// header: a test's common.h that includes ../lib.c puts lib.c into every test
// that includes common.h. A file that includes a header which does not is not
// given lib.c's static functions.
func TestCStaticFunctionOfASourceFileAHeaderIncludes(t *testing.T) {
	atLeastMedium := model.ConfidenceMedium
	got := langEdges(t, map[string]string{
		"lib.h":          "int pub(void);\n",
		"lib.c":          "#include \"lib.h\"\nstatic int parse_value(int x){ return x; }\nint pub(void){ return parse_value(1); }\n",
		"tests/common.h": "#include \"../lib.c\"\n",
		"tests/t1.c":     "#include \"common.h\"\nvoid t1(void){ parse_value(2); }\n",
		"tests/plain.h":  "#include \"../lib.h\"\n",
		"tests/t2.c":     "#include \"plain.h\"\nvoid t2(void){ parse_value(3); pub(); }\n",
		"app.h":          "int run(void);\n",
		"app.c":          "#include \"lib.c\"\nint run(void){ return parse_value(4); }\n",
		"t3.c":           "#include \"app.h\"\nvoid t3(void){ parse_value(5); run(); }\n",
	})
	requireEdge(t, got, "tests/t1.c:t1", "lib.c:parse_value", atLeastMedium)
	requireEdge(t, got, "tests/t2.c:t2", "lib.c:pub", model.ConfidenceLow)
	forbidEdge(t, got, "tests/t2.c:t2", "lib.c:parse_value")
	// app.c pastes lib.c into itself, not into an includer of app.h.
	requireEdge(t, got, "app.c:run", "lib.c:parse_value", atLeastMedium)
	requireEdge(t, got, "t3.c:t3", "app.c:run", model.ConfidenceLow)
	forbidEdge(t, got, "t3.c:t3", "lib.c:parse_value")
}
