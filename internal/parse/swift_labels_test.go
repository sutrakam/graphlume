package parse

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// A Swift call records its labels, and a declaration's can be read from its
// signature even where the signature is cut or carries an attribute.
func TestSwiftArgumentLabels(t *testing.T) {
	res := parse(t, "a.swift", `final class Session {
    func write(to url: String) { }
    func long(_ convertible: URLConvertible,
              method: HTTPMethod = .get,
              parameters: Parameters? = nil,
              encoding: ParameterEncoding = URLEncoding.default,
              headers: HTTPHeaders? = nil,
              interceptor: RequestInterceptor? = nil,
              requestModifier: RequestModifier? = nil) -> DataRequest { fatalError() }
    func built(@Builder content: () -> Int) { }
    init?(`+"`in`"+` x: Int, items: Int...) { }
}
func run(s: Session) {
    s.write(to: "u"); s.write("v")
    s.long(u, method: .post) { } onFail: { }
    let r = Session(in: 1, items: 2, 3)
}
`)
	decls := map[string]string{}
	for _, s := range res.Symbols {
		decls[s.Name] = model.SwiftLabelsOfSignature(s.Signature, s.Name)
	}
	for name, want := range map[string]string{
		"write": "(to:)", "built": "(content:)", "init": "(in:items*:)",
		"long": "(_:method?:parameters?:encoding?:headers?:interceptor?:requestModifier?:)",
	} {
		if decls[name] != want {
			t.Errorf("labels of %s = %q, want %q", name, decls[name], want)
		}
	}
	calls := map[string]bool{}
	for _, r := range res.References {
		if r.TypeArgs != "" {
			calls[r.Name+" "+r.TypeArgs] = true
		}
	}
	for _, want := range []string{"write labels(to:)", "write labels(_:)",
		"long labels(_:method:){_:onFail:}", "Session labels(in:items:_:)"} {
		if !calls[want] {
			t.Errorf("no call %q in %v", want, calls)
		}
	}
}
