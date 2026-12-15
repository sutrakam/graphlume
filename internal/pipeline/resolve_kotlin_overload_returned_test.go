package pipeline

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestKotlinOverloadedProducerKeepsReturnedType: a call on what an overloaded
// function returns. `FunSpec.builder("x")` takes one of two overloads that the
// call does not choose between, so that edge is low; both return Builder, so
// the receiver of `.addCode()` and of `.build()` is a Builder whichever was
// taken, and those edges are as sure as the type is. Where the overloads
// return different types (`Spec.of`), the call on the result is not typed by
// the one taken first.
func TestKotlinOverloadedProducerKeepsReturnedType(t *testing.T) {
	got := langEdges(t, map[string]string{
		"src/main/kotlin/p/FunSpec.kt": `package p

class FunSpec {
  class Builder {
    fun addCode(s: String): Builder = this
    fun build(): FunSpec = FunSpec()
  }
  companion object {
    fun builder(name: String): Builder = Builder()
    fun builder(name: MemberName): Builder = Builder()
  }
}

class MemberName
class Other { fun build(): Int = 1 }
class Left { fun done(): Int = 1 }
class Right { fun done(): Int = 2 }

object Spec {
  fun of(a: String): Left = Left()
  fun of(a: Int): Right = Right()
}
`,
		"src/main/kotlin/p/Use.kt": `package p

fun chained(): FunSpec {
  return FunSpec.builder("x").addCode("y").build()
}

fun stored(): FunSpec {
  val fb = FunSpec.builder("x")
  fb.addCode("y")
  return fb.build()
}

fun open(): Int {
  val s = Spec.of("a")
  return s.done()
}
`,
	})
	high := model.ConfidenceHigh
	for _, w := range []want{
		{"src/main/kotlin/p/Use.kt:chained", "FunSpec.kt:FunSpec.Builder.addCode", high},
		{"src/main/kotlin/p/Use.kt:chained", "FunSpec.kt:FunSpec.Builder.build", high},
		{"src/main/kotlin/p/Use.kt:stored", "FunSpec.kt:FunSpec.Builder.build", high},
	} {
		found := false
		for _, e := range got {
			if e.Kind == model.EdgeCalls && strings.HasSuffix(e.Src, w.Src) && strings.HasSuffix(e.Dst, w.Dst) {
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
		if e.Kind == model.EdgeCalls && strings.HasSuffix(e.Src, ":open") && strings.Contains(e.Dst, ".done") &&
			e.Confidence.AtLeast(model.ConfidenceMedium) {
			t.Errorf("a call on the result of overloads returning different types was typed: %v", e)
		}
		if e.Kind == model.EdgeCalls && strings.Contains(e.Dst, "builder") && e.Confidence.AtLeast(model.ConfidenceMedium) {
			t.Errorf("the overload choice itself was raised: %v", e)
		}
	}
}
