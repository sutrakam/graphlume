package pipeline

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestGoReceiverOfAnotherPackagesTypeIsNotHigh: a name is all that ties a value
// of an unstated type to the one type here that declares the method, and an
// exported method can as well be another package's.
func TestGoReceiverOfAnotherPackagesTypeIsNotHigh(t *testing.T) {
	got := langEdges(t, map[string]string{
		"go.mod":     "module ex.com/ext\n\ngo 1.22\n",
		"box/box.go": "package box\n\ntype Writer struct{}\n\nfunc (w *Writer) Flush() {}\n\nfunc (w *Writer) Settle() {}\n\nfunc (w *Writer) settle() {}\n",
		"box/use.go": "package box\n\n" +
			"func Named(all []any) {\n\tfor _, writer := range load() {\n\t\twriter.Flush()\n\t}\n}\n\n" +
			"func Only() {\n\tfor _, x := range load() {\n\t\tx.Settle()\n\t}\n}\n\n" +
			"func Own() {\n\tfor _, x := range load() {\n\t\tx.settle()\n\t}\n}\n\n" +
			"func Stated(w *Writer) { w.Flush() }\n",
		// An embedded io.Writer is not the Writer of this repository.
		"wrap/wrap.go": "package wrap\n\nimport (\n\t\"io\"\n\n\t\"ex.com/ext/box\"\n)\n\n" +
			"type Std struct{ io.Writer }\n\ntype Mine struct{ *box.Writer }\n\n" +
			"func Leaves(s Std) { s.Flush() }\n\nfunc Stays(m Mine) { m.Flush() }\n",
	})
	want := map[string]model.Confidence{
		"box/use.go:Named":   model.ConfidenceMedium,
		"box/use.go:Only":    model.ConfidenceMedium,
		"box/use.go:Own":     model.ConfidenceHigh,
		"box/use.go:Stated":  model.ConfidenceHigh,
		"wrap/wrap.go:Stays": model.ConfidenceHigh,
	}
	seen := map[string]bool{}
	for _, e := range got {
		switch e.Kind {
		case model.EdgeExtends:
			if e.Src == "wrap/wrap.go:Std" {
				t.Errorf("Std embeds io.Writer and is said to extend %s", e.Dst)
			}
		case model.EdgeCalls:
			conf, ok := want[e.Src]
			if e.Src == "wrap/wrap.go:Leaves" {
				t.Errorf("a call through an embedded io.Writer is bound to %s at %s (%s)", e.Dst, e.Confidence, e.Reason)
			}
			if !ok || e.Dst == "box/use.go:load" {
				continue
			}
			seen[e.Src] = true
			if e.Confidence != conf {
				t.Errorf("%s calls %s at %s (%s), want %s", e.Src, e.Dst, e.Confidence, e.Reason, conf)
			}
		}
	}
	for src := range want {
		if !seen[src] {
			t.Errorf("%s is bound to nothing", src)
		}
	}
}
