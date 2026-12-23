package pipeline

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// okio's Buffer: `copyTo(out, offset = 0L, byteCount)` takes two or three
// arguments and `copyTo(out, offset = 0L)` one or two. A call passing three
// or one is one of them, and nothing else could be; a call passing two
// could be either and stays a recorded choice.
func TestKotlinDefaultsDecideAnOverloadByArgumentCount(t *testing.T) {
	got := langEdges(t, map[string]string{
		"src/main/kotlin/p/Buffer.kt": `package p

class Buffer {
  fun copyTo(
    out: Buffer,
    offset: Long = 0L,
    byteCount: Long,
  ): Buffer = this

  fun copyTo(
    out: Buffer,
    offset: Long = 0L,
  ): Buffer = this
}
`,
		"src/test/kotlin/p/BufferTest.kt": `package p

class BufferTest {
  fun three() {
    val source = Buffer()
    source.copyTo(Buffer(), 0L, 3L)
  }

  fun one() {
    val source = Buffer()
    source.copyTo(Buffer())
  }
}
`,
	})
	want := map[string]int{"BufferTest.three": 4, "BufferTest.one": 10}
	for _, e := range got {
		if e.Kind != model.EdgeCalls || !strings.HasSuffix(e.Dst, "Buffer.copyTo") {
			continue
		}
		for src, line := range want {
			if strings.HasSuffix(e.Src, src) {
				if e.DstLine != line || !e.Confidence.AtLeast(model.ConfidenceHigh) {
					t.Errorf("%s: copyTo bound to the declaration at line %d (%s), want line %d at high", src, e.DstLine, e.Confidence, line)
				}
				delete(want, src)
			}
		}
	}
	if len(want) > 0 {
		t.Errorf("no copyTo edge from %v: %v", want, got)
	}
}

// okio's PriorityQueueTest: `private fun AsyncTimeout(value: Long,
// setTimeoutAt: Boolean = true) = AsyncTimeout().apply { ... }`. The member
// takes one or two arguments, so the call with none inside it constructs the
// imported class; it is not the member calling itself.
func TestKotlinAMemberThatCannotTakeTheCountLeavesTheCallToTheImport(t *testing.T) {
	got := langEdges(t, map[string]string{
		"src/main/kotlin/p/AsyncTimeout.kt": `package p

open class AsyncTimeout {
  fun enter() {}
}
`,
		"src/test/kotlin/q/PriorityQueueTest.kt": `package q

import p.AsyncTimeout

class PriorityQueueTest {
  private fun AsyncTimeout(value: Long, setTimeoutAt: Boolean = true) = AsyncTimeout().apply {
    enter()
  }

  fun use() {
    AsyncTimeout(1L)
  }
}
`,
	})
	member := false
	for _, e := range got {
		if strings.HasSuffix(e.Src, "PriorityQueueTest.AsyncTimeout") && strings.HasSuffix(e.Dst, "PriorityQueueTest.AsyncTimeout") {
			t.Errorf("AsyncTimeout() with no arguments bound to the member that takes one or two: %v", e)
		}
		if e.Kind == model.EdgeCalls && strings.HasSuffix(e.Src, "PriorityQueueTest.use") && strings.HasSuffix(e.Dst, "PriorityQueueTest.AsyncTimeout") {
			member = true
		}
	}
	if !member {
		t.Errorf("AsyncTimeout(1L) did not reach the member that takes it: %v", got)
	}
}
