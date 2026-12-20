package pipeline

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Swift overloads of different lengths are told apart by the number of
// arguments a call passes: labelled ones, a trailing closure, and parameters
// with a default value, which a call may leave out. Overloads of one length
// (Alamofire's `write(_ closure:)` and `write(_ value:)`) differ by type and
// label, which are not indexed, and stay a low choice.
func TestSwiftCallsChooseTheOverloadByArgumentCount(t *testing.T) {
	got := langEdges(t, map[string]string{
		"Sources/Session.swift": `final class Session {
    func request(_ url: String) -> Int { 0 }
    func request(_ url: String, method: String, headers: [String: String] = [:]) -> Int { 1 }
    func upload(_ data: Int, to url: String, progress: (Double) -> Void) { }
    func upload(_ data: Int) { }
    func write<U>(_ closure: (inout Int) -> U) -> U { fatalError() }
    func write(_ value: Int) { }
}
`,
		"Sources/Client.swift": `final class Client {
    let session = Session()

    func one() { _ = session.request("a") }
    func two() { _ = session.request("a", method: "GET") }
    func three() { _ = session.request("a", method: "GET", headers: [:]) }
    func trailing() { session.upload(1, to: "u") { p in print(p) } }
    func plain() { session.upload(1) }
    func value() { session.write(3) }
}
`,
	})
	type key struct {
		src  string
		line int
	}
	calls := map[key]langEdge{}
	for _, e := range got {
		if e.Kind == model.EdgeCalls {
			calls[key{e.Src, e.DstLine}] = e
		}
	}
	for _, w := range []struct {
		src  string
		line int
	}{
		{"Sources/Client.swift:Client.one", 2},
		{"Sources/Client.swift:Client.two", 3},
		{"Sources/Client.swift:Client.three", 3},
		{"Sources/Client.swift:Client.trailing", 4},
		{"Sources/Client.swift:Client.plain", 5},
	} {
		e, ok := calls[key{w.src, w.line}]
		if !ok {
			t.Errorf("%s does not reach the overload at line %d: %v", w.src, w.line, got)
			continue
		}
		if e.Confidence == model.ConfidenceLow {
			t.Errorf("%s -> line %d at low, the count chose it: %+v", w.src, w.line, e)
		}
	}
	for k, e := range calls {
		if k.src == "Sources/Client.swift:Client.value" && e.Confidence != model.ConfidenceLow {
			t.Errorf("write has two overloads of one argument: want low, got %+v", e)
		}
	}
}
