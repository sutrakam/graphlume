package pipeline

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestKotlinExpectAndActualAreOneDeclaration: `expect class Buffer` in
// commonMain and an `actual class Buffer` in jvmMain and in nonJvmMain (a set
// whose platform the name does not say) declare every member again. A call
// in common code reaches the expect member; one in JVM code the JVM actual;
// a top-level `expect fun` called from common code reaches the expect one.
func TestKotlinExpectAndActualAreOneDeclaration(t *testing.T) {
	got := langEdges(t, map[string]string{
		"m/src/commonMain/kotlin/p/Buffer.kt": `package p

expect class Buffer() {
  fun readUtf8(): String
}

expect fun lockIt(): Int
`,
		"m/src/jvmMain/kotlin/p/Buffer.kt": `package p

actual class Buffer {
  actual fun readUtf8(): String = ""
}

actual fun lockIt(): Int = 1
`,
		"m/src/nonJvmMain/kotlin/p/Buffer.kt": `package p

actual class Buffer {
  actual fun readUtf8(): String = ""
}

actual fun lockIt(): Int = 2
`,
		"m/src/commonTest/kotlin/p/CommonTest.kt": `package p

class CommonTest {
  val data: Buffer = Buffer()
  fun reads() {
    data.readUtf8()
    lockIt()
  }
}
`,
		"m/src/nativeMain/kotlin/p/Variant.kt": `package p

expect fun variant(): Int

fun usesVariant(): Int = variant()
`,
		"m/src/unixMain/kotlin/p/Variant.kt": `package p

actual fun variant(): Int = 1
`,
		"m/src/mingwX64Main/kotlin/p/Variant.kt": `package p

actual fun variant(): Int = 2
`,
		"m/src/jvmTest/kotlin/p/JvmTest.kt": `package p

class JvmTest {
  val data: Buffer = Buffer()
  fun reads() {
    data.readUtf8()
  }
}
`,
	})
	for _, w := range []want{
		{"m/src/commonTest/kotlin/p/CommonTest.kt:CommonTest.reads", "m/src/commonMain/kotlin/p/Buffer.kt:Buffer.readUtf8", model.ConfidenceHigh},
		{"m/src/commonTest/kotlin/p/CommonTest.kt:CommonTest.reads", "m/src/commonMain/kotlin/p/Buffer.kt:lockIt", model.ConfidenceHigh},
		{"m/src/jvmTest/kotlin/p/JvmTest.kt:JvmTest.reads", "m/src/jvmMain/kotlin/p/Buffer.kt:Buffer.readUtf8", model.ConfidenceHigh},
		// nativeMain is shared by unixMain and mingwX64Main and sees neither actual.
		{"m/src/nativeMain/kotlin/p/Variant.kt:usesVariant", "m/src/nativeMain/kotlin/p/Variant.kt:variant", model.ConfidenceHigh},
	} {
		found := false
		for _, e := range got {
			if e.Kind == model.EdgeCalls && e.Src == w.Src && e.Dst == w.Dst {
				found = true
				if !e.Confidence.AtLeast(w.Min) {
					t.Errorf("%s -> %s at %s, want %s: %s", w.Src, w.Dst, e.Confidence, w.Min, e.Reason)
				}
			}
		}
		if !found {
			t.Errorf("no edge %s -> %s in %v", w.Src, w.Dst, got)
		}
	}
	for _, e := range got {
		if e.Kind == model.EdgeCalls && e.Src == "m/src/commonTest/kotlin/p/CommonTest.kt:CommonTest.reads" && e.Dst != "m/src/commonMain/kotlin/p/Buffer.kt:Buffer.readUtf8" && e.Dst != "m/src/commonMain/kotlin/p/Buffer.kt:lockIt" {
			t.Errorf("common code bound to %s", e.Dst)
		}
	}
}

// TestKotlinMemberFunctionOutranksAnImportedClass: a test class declares
// `private fun Timeout(value: Long)` and calls `Timeout(2)`; the member is
// nearer than the class `Timeout` the file imports, so the call is the
// member's. Inside the member, `Timeout()` (no arguments) still constructs.
func TestKotlinMemberFunctionOutranksAnImportedClass(t *testing.T) {
	got := langEdges(t, map[string]string{
		"m/src/main/kotlin/a/Timeout.kt": `package a

class Timeout {
  fun set(v: Long) {}
}
`,
		"m/src/test/kotlin/b/QueueTest.kt": `package b

import a.Timeout

class QueueTest {
  fun adds() {
    Timeout(2)
  }

  private fun Timeout(value: Long) = Timeout().apply { set(value) }
}
`,
	})
	src := "m/src/test/kotlin/b/QueueTest.kt:QueueTest.adds"
	found := false
	for _, e := range got {
		if e.Src != src {
			continue
		}
		if e.Dst == "m/src/main/kotlin/a/Timeout.kt:Timeout" {
			t.Errorf("bound to the imported class: %v", e)
		}
		if e.Dst == "m/src/test/kotlin/b/QueueTest.kt:QueueTest.Timeout" {
			found = true
		}
	}
	if !found {
		t.Errorf("no edge to the member in %v", got)
	}
	constructs := false
	for _, e := range got {
		if e.Src == "m/src/test/kotlin/b/QueueTest.kt:QueueTest.Timeout" && e.Dst == "m/src/main/kotlin/a/Timeout.kt:Timeout" {
			constructs = true
		}
	}
	if !constructs {
		t.Errorf("Timeout() in the member does not construct: %v", got)
	}
}

// TestKotlinMemberExtensionInsideItsClass: `private fun Path.requireExist()`
// declared in a class is in scope in that class's own members.
func TestKotlinMemberExtensionInsideItsClass(t *testing.T) {
	got := langEdges(t, map[string]string{
		"m/src/main/kotlin/a/Path.kt": `package a

class Path
`,
		"m/src/main/kotlin/a/Fs.kt": `package a

class Fs {
  fun sink(file: Path) {
    file.requireExist()
  }

  private fun Path.requireExist() {}
}

class Other {
  fun f(file: Path) {
    file.requireExist()
  }
}
`,
	})
	found := false
	for _, e := range got {
		if e.Dst != "m/src/main/kotlin/a/Fs.kt:Fs.requireExist" {
			continue
		}
		switch e.Src {
		case "m/src/main/kotlin/a/Fs.kt:Fs.sink":
			found = true
		case "m/src/main/kotlin/a/Fs.kt:Other.f":
			t.Errorf("reached from outside its class: %v", e)
		}
	}
	if !found {
		t.Errorf("no edge from Fs.sink to requireExist in %v", got)
	}
}
