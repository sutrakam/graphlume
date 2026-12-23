package pipeline

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestKotlinSourceSetsSeeOnlyTheirPlatform: in a Kotlin Multiplatform module a
// definition in one platform's source set is not reachable from common code or
// from another platform's. `install` is declared in nativeMain only, so the
// call in commonTest is not bound to it; `Registry` is an object declared once
// per platform, so a JVM caller (an Android module's src/main) reaches the
// jvmMain one and a JS caller the jsMain one.
func TestKotlinSourceSetsSeeOnlyTheirPlatform(t *testing.T) {
	got := langEdges(t, map[string]string{
		"core/src/commonMain/kotlin/p/Module.kt": `package p

class Module {
  fun ready(): Boolean = true
}
`,
		"core/src/nativeMain/kotlin/p/ModuleExt.kt": `package p

fun Module.install(n: Int) {}
`,
		"core/src/jvmMain/kotlin/p/Registry.kt": `package p

object Registry {
  fun lookup(): Int = 1
}
`,
		"core/src/jsMain/kotlin/p/Registry.kt": `package p

object Registry {
  fun lookup(): Int = 2
}
`,
		"core/src/commonTest/kotlin/p/ModuleTest.kt": `package p

class ModuleTest {
  fun installs(m: Module) {
    m.install(1)
  }
}
`,
		"core/src/jsTest/kotlin/p/JsTest.kt": `package p

fun lookedUp(): Int = Registry.lookup()
`,
		"android/src/main/java/q/Activity.kt": `package q

import p.Registry

class Activity {
  fun onCreate() {
    Registry.lookup()
  }
}
`,
	})
	for _, e := range got {
		if e.Kind != model.EdgeCalls {
			continue
		}
		if strings.Contains(e.Src, "commonTest") && strings.Contains(e.Dst, "nativeMain") {
			t.Errorf("common code bound into nativeMain: %v", e)
		}
		if strings.Contains(e.Src, "android/") && strings.Contains(e.Dst, "jsMain") {
			t.Errorf("a JVM module bound into jsMain: %v", e)
		}
		if strings.Contains(e.Src, "jsTest") && strings.Contains(e.Dst, "jvmMain") {
			t.Errorf("JS code bound into jvmMain: %v", e)
		}
	}
	for _, w := range []want{
		{"android/src/main/java/q/Activity.kt:Activity.onCreate", "core/src/jvmMain/kotlin/p/Registry.kt:Registry.lookup", model.ConfidenceHigh},
		{"core/src/jsTest/kotlin/p/JsTest.kt:lookedUp", "core/src/jsMain/kotlin/p/Registry.kt:Registry.lookup", model.ConfidenceHigh},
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
}
