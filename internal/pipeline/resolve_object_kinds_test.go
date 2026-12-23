package pipeline

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// edgeOf returns the edge from src to dst, by FQN suffix.
func edgeOf(got []langEdge, src, dst string) (langEdge, bool) {
	for _, e := range got {
		if strings.HasSuffix(e.Src, src) && strings.HasSuffix(e.Dst, dst) {
			return e, true
		}
	}
	return langEdge{}, false
}

// A Kotlin `object` is a class flagged singleton and a companion's members are
// its class's: a call on the object and a call on the class through its
// companion both bind, and the object's members and the companion's are
// methods.
func TestKotlinObjectsAndCompanionsAfterTheKindChange(t *testing.T) {
	got := langEdges(t, map[string]string{
		"app/Widget.kt": "package app\n\n" +
			"class Widget(val n: Int) {\n" +
			"    fun size(): Int = n\n" +
			"    companion object {\n" +
			"        fun create(): Widget = Widget(1)\n" +
			"    }\n" +
			"}\n\n" +
			"object Registry {\n" +
			"    fun lookup(name: String): Widget = Widget.create()\n" +
			"}\n\n" +
			"open class Base\n" +
			"class Derived : Base()\n\n" +
			"fun use() {\n" +
			"    Registry.lookup(\"a\")\n" +
			"    val w = Widget.create()\n" +
			"    w.size()\n" +
			"}\n",
	})
	high := model.ConfidenceHigh
	requireEdge(t, got, "app/Widget.kt:use", "app/Widget.kt:Registry.lookup", high)
	requireEdge(t, got, "app/Widget.kt:use", "app/Widget.kt:Widget.create", high)
	requireEdge(t, got, "app/Widget.kt:Registry.lookup", "app/Widget.kt:Widget.create", high)
	requireEdge(t, got, "app/Widget.kt:use", "app/Widget.kt:Widget.size", high)
	if e, ok := edgeOf(got, "app/Widget.kt:Widget.create", "app/Widget.kt:Widget"); !ok || e.Kind != model.EdgeInstantiates {
		t.Errorf("Widget(1) in the companion: %+v (found %v), want INSTANTIATES of the class", e, ok)
	}
	if e, ok := edgeOf(got, "app/Widget.kt:use", "app/Widget.kt:Registry.lookup"); ok && e.DstKind != model.KindMethod {
		t.Errorf("Registry.lookup is a %s, want a method", e.DstKind)
	}
	requireEdge(t, got, "app/Widget.kt:Derived", "app/Widget.kt:Base", high)
}

// A Scala companion is no symbol of its own: `Widget.create()` binds to the
// member the class and its companion share a name with, `new Widget(1)`
// constructs the class, and a standalone object called by name is its apply.
func TestScalaObjectsAndCompanionsAfterTheKindChange(t *testing.T) {
	got := langEdges(t, map[string]string{
		"app/Widget.scala": "package app\n\n" +
			"class Widget(val n: Int) {\n" +
			"  def size(): Int = n\n" +
			"}\n\n" +
			"object Widget {\n" +
			"  def create(): Widget = new Widget(1)\n" +
			"}\n\n" +
			"object exists {\n" +
			"  def apply(p: String): Boolean = true\n" +
			"}\n\n" +
			"trait Shape\n" +
			"class Circle extends Shape\n\n" +
			"object Main {\n" +
			"  def run(): Unit = {\n" +
			"    val w = Widget.create()\n" +
			"    w.size()\n" +
			"    exists(\"p\")\n" +
			"  }\n" +
			"}\n",
	})
	high := model.ConfidenceHigh
	requireEdge(t, got, "app/Widget.scala:Main.run", "app/Widget.scala:Widget.create", high)
	requireEdge(t, got, "app/Widget.scala:Main.run", "app/Widget.scala:exists.apply", high)
	if e, ok := edgeOf(got, "app/Widget.scala:Widget.create", "app/Widget.scala:Widget"); !ok || e.Kind != model.EdgeInstantiates || e.DstKind != model.KindClass {
		t.Errorf("new Widget(1): %+v (found %v), want INSTANTIATES of the class", e, ok)
	}
	requireEdge(t, got, "app/Widget.scala:Circle", "app/Widget.scala:Shape", high)
	for _, e := range got {
		if e.Kind == model.EdgeCalls && e.DstKind == model.KindClass {
			t.Errorf("a call bound to a class as a call: %s -> %s (%s)", e.Src, e.Dst, e.Reason)
		}
	}
	if t.Failed() {
		for _, e := range got {
			fmt.Printf("  %s -> %s %s %s %s\n", e.Src, e.Dst, e.Kind, e.Confidence, e.DstKind)
		}
	}
}

// Python and Rust members are methods now, and calls reach them as before:
// on self, on the class, on a value of the type, through `Type::f`.
func TestPythonAndRustMethodsStillBind(t *testing.T) {
	high := model.ConfidenceHigh
	t.Run("python", func(t *testing.T) {
		got := langEdges(t, map[string]string{
			"app/svc.py": "class Service:\n" +
				"    def run(self):\n" +
				"        self.helper()\n" +
				"        Service.build()\n" +
				"    def helper(self):\n" +
				"        pass\n" +
				"    @staticmethod\n" +
				"    def build():\n" +
				"        return Service()\n\n" +
				"def main():\n" +
				"    s = Service()\n" +
				"    s.run()\n",
		})
		requireEdge(t, got, "app/svc.py:Service.run", "app/svc.py:Service.helper", high)
		requireEdge(t, got, "app/svc.py:Service.run", "app/svc.py:Service.build", high)
		requireEdge(t, got, "app/svc.py:main", "app/svc.py:Service.run", high)
		if e, ok := edgeOf(got, "app/svc.py:main", "app/svc.py:Service.run"); ok && e.DstKind != model.KindMethod {
			t.Errorf("Service.run is a %s, want a method", e.DstKind)
		}
	})
	t.Run("rust", func(t *testing.T) {
		got := langEdges(t, map[string]string{
			"src/lib.rs": "pub struct Counter { n: u32 }\n\n" +
				"impl Counter {\n" +
				"    pub fn new() -> Counter { Counter { n: 0 } }\n" +
				"    pub fn bump(&mut self) { self.n += 1; }\n" +
				"}\n\n" +
				"pub fn run() {\n" +
				"    let mut c = Counter::new();\n" +
				"    c.bump();\n" +
				"}\n",
		})
		requireEdge(t, got, "src/lib.rs:run", "src/lib.rs:Counter.new", high)
		requireEdge(t, got, "src/lib.rs:run", "src/lib.rs:Counter.bump", high)
		if e, ok := edgeOf(got, "src/lib.rs:run", "src/lib.rs:Counter.new"); ok && e.DstKind != model.KindMethod {
			t.Errorf("Counter::new is a %s, want a method", e.DstKind)
		}
	})
}
