package parse

import "testing"

// Swift: a declaration counts its parameters, a default value making the
// count a range and a variadic parameter an open tail; a call counts its
// arguments, labelled or not, and each trailing closure.
func TestSwiftArity(t *testing.T) {
	res := parse(t, "a.swift", `final class Protected<T> {
    func write<U>(_ closure: (inout T) throws -> U) rethrows -> U { fatalError() }
    func write(_ value: T) { }
    func put(_ a: Int, b: Int = 2) { }
    func log(_ items: Any..., separator: String = " ") { }
    func none() { }
    func map(_ x: Int, body: (Int) -> Int, onFail: (Error) -> Void) { }
    init(value: T) { }
}
protocol Store {
    func get(key: String, at: Int) -> Int
}
func run(p: Protected<String>, s: Store) {
    p.write("x")
    p.write { $0 = "y" }
    p.put(1, b: 3)
    p.put(1)
    p.log(1, 2, 3)
    p.none()
    p.map(1) { a in a } onFail: { e in e }
    _ = s.get(key: "k", at: 1)
}
`)
	checkArity(t, res,
		map[string]string{"write": "1,1", "put": "1-2", "log": "0+", "none": "0", "map": "3", "init": "1", "get": "2"},
		map[string]string{"write": "1,1", "put": "2,1", "log": "3", "none": "0", "map": "3", "get": "2"},
	)
}
