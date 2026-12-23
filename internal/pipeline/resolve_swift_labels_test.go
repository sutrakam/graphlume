package pipeline

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Swift overloads of one length are told apart by their argument labels.
// Overloads whose labels are the same differ by type, which is compared for a
// trailing closure only, and stay a low choice; so does a call whose labels no declaration takes.
func TestSwiftCallsChooseTheOverloadByLabel(t *testing.T) {
	got := langEdges(t, map[string]string{
		"Sources/Lib/Store.swift": `final class Store {
    func write(_ closure: (Int) -> Void) { }
    func write(to url: String) { }
    func write(x: Int, mode: Int = 0) { }
    func each(_ a: Int, body: () -> Void) { }
    func each(at a: Int, body: () -> Void) { }
    func same(_ a: Int) { }
    func same(_ a: String) { }
    func check(_ a: Int) { }
}
func free(x: Int) { }
func free(y: Int) { }
func here() { free(y: 1) }
`,
		"Sources/Lib/Checks.swift": `extension Store {
    func check(with a: Int) { }
}
`,
		"Sources/Lib/Client.swift": `final class Client {
    let store = Store()
    func plain() { store.write({ _ in }) }
    func trailing() { store.write { _ in } }
    func url() { store.write(to: "u") }
    func defaulted() { store.write(x: 1) }
    func eachAt() { store.each(at: 1) { } }
    func same() { store.same(1) }
    func other() { store.write(zz: 1) }
    func check() { store.check(1) }
    func checkWith() { store.check(with: 1) }
}
`,
	})
	calls := map[string]langEdge{}
	for _, e := range got {
		if e.Kind == model.EdgeCalls {
			calls[e.Src[strings.LastIndexAny(e.Src, ".:")+1:]] = e
		}
	}
	for _, w := range []struct {
		src  string
		line int
		want model.Confidence
	}{
		{"plain", 2, model.ConfidenceHigh},
		{"trailing", 2, model.ConfidenceHigh}, // it may fill any label, and only this one holds a function
		{"url", 3, model.ConfidenceHigh},
		{"defaulted", 4, model.ConfidenceHigh},
		{"eachAt", 6, model.ConfidenceHigh},
		{"same", 7, model.ConfidenceLow},
		{"other", 2, model.ConfidenceLow},
		{"check", 9, model.ConfidenceHigh},
		{"checkWith", 2, model.ConfidenceHigh},
		{"here", 12, model.ConfidenceHigh},
	} {
		e, ok := calls[w.src]
		if !ok || e.DstLine != w.line || e.Confidence != w.want {
			t.Errorf("%s: got %+v, want line %d at %s", w.src, e, w.line, w.want)
		}
	}
}
