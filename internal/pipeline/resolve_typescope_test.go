package pipeline

import "testing"

// TestTypeNameIsLookedUpFromItsNamespace: of two types of one name, the one a
// name means is the one the namespaces around the call declare.
func TestTypeNameIsLookedUpFromItsNamespace(t *testing.T) {
	store := func(module string) string {
		return "module " + module + `
  class Store
    def initialize(x)
    end
    def self.open(x)
      1
    end
    def put(x)
      1
    end
  end
  class Uses
    def run(s : Store)
      Store.new(1)
      Store.open(1)
      s.put(1)
    end
  end
end
`
	}
	crystal := map[string]string{
		"a.cr": store("A"),
		"b.cr": store("B") + "module B\n  def self.far\n    A::Store.open(1)\n  end\nend\n",
		"c.cr": store("P") + store("Q"),
		"top.cr": `def top
  Store.open(1)
  B::Store.open(1)
  Nowhere::Store.open(1)
end
`,
		"only.cr": "module Z\n  class Single\n    def self.go(x)\n      1\n    end\n  end\nend\n",
		"inc.cr":  "include Z\ndef inc\n  Single.go(1)\nend\n",
	}
	zig := map[string]string{
		"a.zig": `const A = struct {
    const H = struct {
        fn go() void {}
    };
    fn run() void {
        H.go();
    }
};
const B = struct {
    const H = struct {
        fn go() void {}
    };
    fn run() void {
        H.go();
    }
};
fn one() void {
    const L = struct {
        fn go() void {}
    };
    L.go();
}
fn two() void {
    const L = struct {
        fn go() void {}
        fn again(self: *L) void { self.go(); }
    };
    L.go();
}
`,
	}
	uses := func(ns, file string) []string {
		return []string{
			ns + ".Uses.run > " + file + ":" + ns + ".Store", ns + ".Uses.run > " + file + ":" + ns + ".Store.open",
			ns + ".Uses.run > " + file + ":" + ns + ".Store.put",
		}
	}
	runScopeCases(t, []scopeCase{
		{name: "crystal", in: "a.cr", files: crystal, want: uses("A", "a.cr")},
		{name: "crystal path", in: "b.cr", files: crystal, want: append(uses("B", "b.cr"), "B.far > a.cr:A.Store.open")},
		{name: "crystal one file", in: "c.cr", files: crystal, want: append(uses("P", "c.cr"), uses("Q", "c.cr")...)},
		{name: "crystal top", in: "top.cr", files: crystal, want: []string{"top > b.cr:B.Store.open"}},
		{name: "crystal include", in: "inc.cr", files: crystal, want: []string{"inc > only.cr:Z.Single.go"}},
		{name: "zig", in: "a.zig", files: zig, want: []string{
			"A.run > a.zig:A.H.go", "B.run > a.zig:B.H.go",
			"one > a.zig:one.<locals>.L.go", "two > a.zig:two.<locals>.L.go",
			"two.<locals>.L.again > a.zig:two.<locals>.L.go",
		}},
	})
}

// TestZigStructsWithoutAName: `self.f()` reaches the struct it is written in
// when that is the file or what a generic function returns, and a type taken
// from an imported module is that module's.
func TestZigStructsWithoutAName(t *testing.T) {
	list := func(name string) string {
		return "pub fn " + name + `(comptime T: type) type {
    return struct {
        const Self = @This();
        items: []T,
        pub fn x(self: *Self) void { _ = self; }
        pub fn y(self: *Self) void { self.x(); }
    };
}
`
	}
	files := map[string]string{
		"file.zig": "const Self = @This();\nn: u32,\npub fn x(self: *Self) void { _ = self; }\npub fn y(self: *Self) void { self.x(); }\n",
		"free.zig": "pub fn x() void {}\npub fn y(self: *Other) void { self.x(); }\n",
		"list.zig": list("List") + list("Other"),
		"lib/mod.zig": `pub const S = struct {
    pub fn init() S { return .{}; }
};
pub const Name = struct {
    pub fn init() Name { return .{}; }
};
pub fn free() void {}
`,
		"near.zig": "pub const S = struct {\n    pub fn init() S { return .{}; }\n};\npub const Name = struct {\n    pub fn init() Name { return .{}; }\n};\n",
		"use.zig": `const mod = @import("lib/mod.zig");
const S = mod.S;
const Name = mod.Name;
const R = @import("lib/mod.zig").S;
const f = mod.free;
fn a() void { _ = S.init(); }
fn b() void { _ = R.init(); }
fn c() void { _ = Name.init(); }
fn d() void { f(); }
`,
	}
	runScopeCases(t, []scopeCase{
		{name: "file", in: "file.zig", files: files, want: []string{"y > file.zig:x"}},
		{name: "no struct", in: "free.zig", files: files, want: nil},
		{name: "returned", in: "list.zig", files: files, want: []string{
			"List.<locals>.y > list.zig:List.<locals>.x", "Other.<locals>.y > list.zig:Other.<locals>.x",
		}},
		{name: "taken from a module", in: "use.zig", files: files, want: []string{
			"a > lib/mod.zig:S.init", "b > lib/mod.zig:S.init", "c > lib/mod.zig:Name.init", "d > lib/mod.zig:free",
		}},
	})
}

// TestGDScriptInnerClassPath: `Script.Inner.f()` is the Inner of that script.
func TestGDScriptInnerClassPath(t *testing.T) {
	script := func(name string) string {
		return "class_name " + name + "\nextends Base\nclass Helper:\n\tstatic func st():\n\t\tpass\n"
	}
	files := map[string]string{
		"base.gd": "class_name Base\nfunc from_base():\n\tpass\n",
		"one.gd":  script("One"),
		"two.gd":  script("Two"),
		"use.gd": `extends Node
const Pre = preload("res://two.gd")
class Helper:
	static func st():
		pass
func a():
	One.Helper.st()
func b():
	Pre.Helper.st()
func c():
	Helper.st()
func d():
	One.Missing.st()
func e():
	One.Helper.from_base()
func f():
	One.from_base()
func g():
	One.Helper.new()
`,
	}
	runScopeCases(t, []scopeCase{{name: "gdscript", in: "use.gd", files: files, want: []string{
		"use.a > one.gd:One.Helper.st", "use.b > two.gd:Two.Helper.st", "use.c > use.gd:use.Helper.st",
		"use.f > base.gd:Base.from_base", "use.g > one.gd:One.Helper",
	}}})
}
