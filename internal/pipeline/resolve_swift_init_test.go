package pipeline

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// `Foo(x:)` constructs Foo, which stays an INSTANTIATES edge to the type, and
// also runs the initialiser its labels single out, which is a CALLS edge. A
// type that declares no initialiser that fits, or several, has the first only.
// The second is never surer than the first, which is medium for a type the
// repository also extends.
func TestSwiftConstructionReachesTheInitialiser(t *testing.T) {
	got := langEdges(t, map[string]string{
		"Sources/Lib/Foo.swift": `final class Foo {
    init(x: Int) { }
    init(y: Int, z: Int = 0) { }
    init(same: Int) { }
    init(same: String) { }
    init(run: () -> Void) { }
    struct Inner {
        init(x: Int) { }
    }
    func byInner() { _ = Inner(x: 1) }
}
struct Plain { let x: Int }
struct Mixed { let a: Int }
extension Mixed {
    init(b: Int) { self.a = b }
}
struct Solo {
    init(at x: Int) { }
    init(to x: Int) { }
}
`,
		"Sources/Lib/More.swift": `extension Foo {
    convenience init(far: Int) { self.init(x: far) }
}
extension Data {
    init(hex: String) { }
}
`,
		"Sources/Lib/Use.swift": `final class Use {
    func byX() { _ = Foo(x: 1) }
    func byY() { _ = Foo(y: 1) }
    func bySame() { _ = Foo(same: 1) }
    func byRun() { _ = Foo { } }
    func byFar() { _ = Foo(far: 1) }
    func byOther() { _ = Foo(zz: 1) }
    func bySolo() { _ = Solo(to: 1) }
    func byPlain() { _ = Plain(x: 1) }
    func byMember() { _ = Mixed(a: 1) }
    func byMixed() { _ = Mixed(b: 1) }
}
func free() { _ = Foo(x: 2) }
`,
	})
	built := callsBySource(got, model.EdgeInstantiates)
	calls := callsBySource(got, model.EdgeCalls)
	for _, w := range []struct {
		src, typ string
		init     string // "" for none
		line     int
		want     model.Confidence
	}{
		{"byX", "Foo.swift:Foo", "Foo.swift:Foo.init", 2, model.ConfidenceMedium},
		{"byY", "Foo.swift:Foo", "Foo.swift:Foo.init", 3, model.ConfidenceMedium},
		{"bySame", "Foo.swift:Foo", "", 0, ""},
		{"byRun", "Foo.swift:Foo", "Foo.swift:Foo.init", 6, model.ConfidenceMedium},
		{"byFar", "Foo.swift:Foo", "More.swift:Foo.init", 2, model.ConfidenceMedium},
		{"byOther", "Foo.swift:Foo", "", 0, ""},
		{"bySolo", "Foo.swift:Solo", "Foo.swift:Solo.init", 19, model.ConfidenceHigh},
		{"byInner", "Foo.swift:Foo.Inner", "Foo.swift:Foo.Inner.init", 8, model.ConfidenceHigh},
		{"byPlain", "Foo.swift:Plain", "", 0, ""},
		{"byMember", "Foo.swift:Mixed", "", 0, ""},
		// A type whose own body declares no initialiser keeps the one the
		// compiler makes, whose labels are not read.
		{"byMixed", "Foo.swift:Mixed", "Foo.swift:Mixed.init", 15, model.ConfidenceMedium},
		{"free", "Foo.swift:Foo", "Foo.swift:Foo.init", 2, model.ConfidenceMedium},
	} {
		if es := built[w.src]; len(es) != 1 || !strings.HasSuffix(es[0].Dst, w.typ) {
			t.Errorf("%s: constructs %+v, want %s", w.src, es, w.typ)
		}
		es := calls[w.src]
		if w.init == "" {
			if len(es) != 0 {
				t.Errorf("%s: calls %+v, want no initialiser", w.src, es)
			}
			continue
		}
		if len(es) != 1 || !strings.HasSuffix(es[0].Dst, w.init) || es[0].DstLine != w.line || es[0].Confidence != w.want {
			t.Errorf("%s: calls %+v, want %s line %d at %s", w.src, es, w.init, w.line, w.want)
		}
	}
}
