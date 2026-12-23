package pipeline

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestKotlinBareCallArityRulesOutEnclosingMember: `withIndent { ... }` inside
// a test method itself named `withIndent()` passes one argument, a lambda, and
// the method takes none: the call is to the library's extension, not a
// recursion. A member that takes the count is still the one called.
func TestKotlinBareCallArityRulesOutEnclosingMember(t *testing.T) {
	got := langEdges(t, map[string]string{
		"src/main/kotlin/p/Code.kt": `package p

class Code {
  class Builder {
    fun add(s: String): Builder = this
  }
}

fun Code.Builder.withIndent(body: Code.Builder.() -> Unit): Code.Builder = this
`,
		"src/test/kotlin/p/CodeTest.kt": `package p

class CodeTest {
  fun withIndent() {
    val b = Code.Builder()
    b.apply {
      withIndent {
        add("x")
      }
    }
  }

  fun helper(n: Int): Int = n

  fun usesHelper() {
    helper(1)
  }
}
`,
	})
	foundHelper := false
	for _, e := range got {
		if e.Kind != model.EdgeCalls {
			continue
		}
		if strings.HasSuffix(e.Src, "CodeTest.withIndent") && strings.HasSuffix(e.Dst, "CodeTest.withIndent") {
			t.Errorf("a call passing a lambda bound to the method that takes nothing: %v", e)
		}
		if strings.HasSuffix(e.Src, "CodeTest.usesHelper") && strings.HasSuffix(e.Dst, "CodeTest.helper") && e.Confidence.AtLeast(model.ConfidenceHigh) {
			foundHelper = true
		}
	}
	if !foundHelper {
		t.Errorf("the member that takes the count was not bound at high: %v", got)
	}
}
