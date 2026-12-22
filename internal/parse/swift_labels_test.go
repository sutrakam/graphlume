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

// An initialiser, a deinitialiser and a subscript are named by a keyword and
// are members of their type all the same.
func TestSwiftKeywordNamedMembersHaveAnOwner(t *testing.T) {
	res := parse(t, "a.swift", `struct Outer {
    init(x: Int) { }
    subscript(i: Int) -> Int { i }
    final class Inner {
        init() { }
        deinit { }
    }
}
extension Outer {
    init(y: Int) { self.init(x: y) }
}
`)
	got := map[string]int{}
	for _, s := range res.Symbols {
		got[s.FQN]++
	}
	for fqn, n := range map[string]int{"a.swift:Outer.init": 2, "a.swift:Outer.subscript": 1,
		"a.swift:Outer.Inner.init": 1, "a.swift:Outer.Inner.deinit": 1} {
		if got[fqn] != n {
			t.Errorf("%s declared %d times, want %d: %v", fqn, got[fqn], n, got)
		}
	}
}

// The selector an attribute above a declaration states is in its signature,
// in front, whatever stands between the two; a plain @objc, a comment and a
// string are not one.
func TestSwiftStatedSelectorIsInTheSignature(t *testing.T) {
	res := parse(t, "a.swift", `class A: NSObject {
    @objc(pay:for:)
    // not @objc(no:no:)
    @available(iOS 13, *)
    @discardableResult
    public func pay(_ a: Int, tip: Int) -> Int { 1 }
    @objc(initWithCart:) /* old */
    init(user: Int) { }
    @objc(same:line:) func same(_ a: Int, b: Int) { }
    @objc
    func plain(_ a: Int) { }
    @available(*, message: "was @objc(no:)")
    func text(_ a: Int) { }
}
@objc protocol P {
    @objc(ask:now:)
    optional func ask(_ x: Int, z: Int)
}
`)
	got := map[string]string{}
	for _, s := range res.Symbols {
		got[s.Name] = s.Signature
	}
	for name, want := range map[string]string{
		"pay":   "@objc(pay:for:) public func pay(_ a: Int, tip: Int) -> Int",
		"init":  "@objc(initWithCart:) init(user: Int)",
		"same":  "@objc(same:line:) func same(_ a: Int, b: Int)",
		"plain": "func plain(_ a: Int)",
		"text":  "func text(_ a: Int)",
		"ask":   "@objc(ask:now:) optional func ask(_ x: Int, z: Int)",
	} {
		if got[name] != want {
			t.Errorf("signature of %s = %q, want %q", name, got[name], want)
		}
	}
}
