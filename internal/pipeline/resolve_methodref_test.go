package pipeline

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// A Java method reference is a reference to the method it names, not a call,
// and an annotation reaches the annotation type the repository declares.
func TestJavaMethodReferencesAndAnnotations(t *testing.T) {
	got := langEdges(t, map[string]string{
		"src/a/Audited.java": "package a;\npublic @interface Audited {}\n",
		"src/a/A.java": `package a;
import java.util.List;
class A {
  @Audited
  void run(List<String> xs) { xs.forEach(this::show); xs.stream().map(A::conv); }
  static String conv(String s) { return s; }
  void show(String s) {}
}
`,
	})
	type key struct {
		src, dst string
		kind     model.EdgeKind
	}
	have := map[key]bool{}
	for _, e := range got {
		have[key{e.Src, e.Dst, e.Kind}] = true
		if e.Kind == model.EdgeCalls && (e.Dst == "src/a/A.java:A.show" || e.Dst == "src/a/A.java:A.conv") {
			t.Errorf("a method reference is a call: %+v", e)
		}
	}
	run := "src/a/A.java:A.run"
	for _, dst := range []string{"src/a/A.java:A.show", "src/a/A.java:A.conv", "src/a/Audited.java:Audited"} {
		if !have[key{run, dst, model.EdgeReferences}] {
			t.Errorf("no reference %s -> %s: %v", run, dst, got)
		}
	}
}
