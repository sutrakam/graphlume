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
