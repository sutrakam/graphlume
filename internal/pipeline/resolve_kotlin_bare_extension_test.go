package pipeline

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestKotlinBareExtensionNeedsThis: `fun Holder.option()` is reached by a bare
// `option()` only where `this` is a Holder. In a class whose ancestor is a
// Holder the call is that, and stays high; in a lambda inside a class that is
// no Holder, `this` is the lambda's receiver, which the index cannot see, and
// Scope declares a member `option` that such a receiver would call instead, so
// the binding by name to the extension is not high.
func TestKotlinBareExtensionNeedsThis(t *testing.T) {
	got := langEdges(t, map[string]string{
		"lib/src/main/kotlin/a/Holder.kt": `package a

interface Holder
abstract class Group : Holder

fun Holder.option(): Int = 1
`,
		"lib/src/main/kotlin/a/Scope.kt": `package a

class Scope {
  fun option(): Int = 2
}

fun define(body: Scope.() -> Int): Int = Scope().body()
`,
		"app/src/test/kotlin/b/Uses.kt": `package b

import a.Group
import a.option
import a.define

class Options : Group() {
  val name = option()
}

class Unrelated {
  fun build() {
    define { option() }
  }
}
`,
	})
	foundGroup := false
	for _, e := range got {
		if e.Kind != model.EdgeCalls || !strings.HasSuffix(e.Dst, "Holder.kt:option") {
			continue
		}
		if strings.Contains(e.Src, "Unrelated") && e.Confidence.AtLeast(model.ConfidenceHigh) {
			t.Errorf("a bare call in a lambda of a class that is no Holder bound at high: %v", e)
		}
		if strings.Contains(e.Src, "Options") {
			foundGroup = true
			if !e.Confidence.AtLeast(model.ConfidenceHigh) {
				t.Errorf("a bare call in a class whose ancestor is the extended type is not high: %v", e)
			}
		}
	}
	if !foundGroup {
		t.Errorf("no edge from Options to option: %v", got)
	}
}
