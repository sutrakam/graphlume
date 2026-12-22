package pipeline

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// callsBySource is the CALLS edges of a fixture by the last name of the caller.
func callsBySource(edges []langEdge, kind model.EdgeKind) map[string][]langEdge {
	out := map[string][]langEdge{}
	for _, e := range edges {
		if e.Kind == kind {
			name := e.Src[strings.LastIndexAny(e.Src, ".:")+1:]
			out[name] = append(out[name], e)
		}
	}
	return out
}

// A call that passes only a trailing closure reaches the one overload whose
// parameter can hold a function. Where two can (two function types, or a
// typealias of one, wherever it is declared), it stays a low choice.
func TestSwiftTrailingClosureChoosesTheOverloadThatTakesOne(t *testing.T) {
	got := langEdges(t, map[string]string{
		"Sources/Lib/Aliases.swift": `typealias Handler = (Int) -> Void
typealias Ident = String
`,
		"Sources/Lib/Store.swift": `struct Item { let x: Int }
final class Store {
    func write(to url: URL) { }
    func write(_ closure: (Int) -> Void) { }
    func opt(_ item: Item) { }
    func opt(done: (@Sendable (Int) -> Void)? = nil) { }
    func two(ok: @escaping (Int) -> Void) { }
    func two(fail: (String) -> Void) { }
    func alias(_ h: Handler) { }
    func alias(all: () -> Void) { }
    func ident(_ i: Ident) { }
    func ident(all: () -> Void) { }
    func none(_ a: Int) { }
    func none(b: String) { }
    func auto(_ a: @autoclosure () -> Bool) { }
    func auto(all: () -> Void) { }
    func long(_ convertible: URLConvertible, method: HTTPMethod = .get, parameters: Parameters? = nil, encoding: ParameterEncoding = URLEncoding.default, headers: HTTPHeaders? = nil, interceptor: String) { }
    func long(_ convertible: URLConvertible, method: HTTPMethod = .get, parameters: Parameters? = nil, encoding: ParameterEncoding = URLEncoding.default, headers: HTTPHeaders? = nil, completion: @escaping () -> Void) { }
    func far(_ a: Int) { }
}
`,
		"Sources/Lib/Far.swift": `extension Store {
    func far(_ body: () -> Void) { }
}
`,
		"Sources/Lib/Client.swift": `final class Client {
    let store = Store()
    func callWrite() { store.write { _ in } }
    func callOpt() { store.opt { _ in } }
    func callTwo() { store.two { _ in } }
    func callAlias() { store.alias { } }
    func callIdent() { store.ident { } }
    func callNone() { store.none { } }
    func callAuto() { store.auto { } }
    func callLong() { store.long(u) { } }
    func callFar() { store.far { } }
    func callNear() { store.far(1) }
}
`,
	})
	calls := callsBySource(got, model.EdgeCalls)
	for _, w := range []struct {
		src, file string
		line      int
		want      model.Confidence
	}{
		{"callWrite", "Store.swift", 4, model.ConfidenceHigh},
		{"callOpt", "Store.swift", 6, model.ConfidenceHigh},
		{"callTwo", "Store.swift", 7, model.ConfidenceLow},
		{"callAlias", "Store.swift", 9, model.ConfidenceLow},
		{"callIdent", "Store.swift", 12, model.ConfidenceHigh},
		{"callNone", "Store.swift", 13, model.ConfidenceLow},
		{"callAuto", "Store.swift", 16, model.ConfidenceHigh},
		{"callLong", "Store.swift", 18, model.ConfidenceHigh},
		{"callFar", "Far.swift", 2, model.ConfidenceHigh},
	} {
		es := calls[w.src]
		if len(es) != 1 || es[0].DstLine != w.line || es[0].Confidence != w.want || !strings.Contains(es[0].Dst, w.file) {
			t.Errorf("%s: got %+v, want %s line %d at %s", w.src, es, w.file, w.line, w.want)
		}
	}
}
