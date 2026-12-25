package pipeline

import (
	"slices"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// scopeCase is one file whose calls depend on where a name is bound. want is
// every call and construction made in the file named by in, as
// "caller > callee-file:callee", with the confidence when it is not high.
type scopeCase struct {
	name  string
	in    string
	files map[string]string
	want  []string
}

func runScopeCases(t *testing.T, cases []scopeCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, e := range langEdges(t, c.files) {
				if e.Kind != model.EdgeCalls && e.Kind != model.EdgeInstantiates {
					continue
				}
				src, ok := strings.CutPrefix(e.Src, c.in+":")
				if !ok {
					continue
				}
				line := src + " > " + e.Dst
				if e.Confidence != model.ConfidenceHigh {
					line += " " + string(e.Confidence)
				}
				got = append(got, line)
			}
			want := slices.Clone(c.want)
			slices.Sort(got)
			got = slices.Compact(got) // one edge per line of evidence
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("calls made in %s\n got %s\nwant %s", c.in, strings.Join(got, "\n     "), strings.Join(want, "\n     "))
			}
		})
	}
}

// TestImportHoldsInItsScope: an import written in a function binds its names
// in that function, whatever another function of the file binds them to.
func TestImportHoldsInItsScope(t *testing.T) {
	runScopeCases(t, []scopeCase{
		{
			name: "python", in: "cli.py",
			files: map[string]string{
				"a.py": "def main():\n    return 1\n\ndef only_a():\n    return 1\n",
				"b.py": "def main():\n    return 2\n",
				"cli.py": `from a import only_a as shared


def g():
    from a import main as m
    return m()


def h():
    from b import main as m

    def inner():
        return m()

    return m() + inner()


def i():
    from b import main
    return main()


def j():
    from a import main
    return main()


def k():
    return shared()


def main():
    from b import main
    return main()


def outside():
    return m()


def last():
    return main()
`,
			},
			want: []string{
				"g > a.py:main", "h > b.py:main", "h > cli.py:h.<locals>.inner", "h.<locals>.inner > b.py:main",
				"i > b.py:main", "j > a.py:main", "k > a.py:only_a", "main > b.py:main", "last > cli.py:main",
			},
		},
		{
			// The import in __init__ says the file deals with that module, not
			// what the name means in another method.
			name: "python value", in: "feed.py",
			files: map[string]string{
				"message.py": "class Message:\n    def attach_part(self):\n        pass\n\ndef parse_all():\n    pass\n",
				"feed.py": `class Feed:
    def __init__(self):
        import message
        from message import Message
        self.cur = Message()

    def close(self, cur):
        cur.attach_part()

    def other(self, message):
        message.parse_all()
`,
			},
			want: []string{"Feed.__init__ > message.py:Message", "Feed.close > message.py:Message.attach_part medium"},
		},
		{
			// The type of self.out was read in setup, and means what the
			// import there says: stream's Buffer, which the index does not
			// hold, so a call on it is not one of an unrelated file's.
			name: "python type of an attribute", in: "server.py",
			files: map[string]string{
				"stream.py": "from _stream import Buffer\n",
				"pure.py":   "class Buffer:\n    def getvalue(self):\n        pass\n",
				"disk.py":   "class Disk:\n    def sync(self):\n        pass\n",
				"net.py":    "class Disk:\n    def sync(self):\n        pass\n",
				"server.py": `class Handler:
    def setup(self):
        from stream import Buffer
        from net import Disk
        self.out = Buffer()
        self.disk = Disk()

    def finish(self):
        self.out.getvalue()
        self.disk.sync()
`,
			},
			want: []string{
				"Handler.setup > net.py:Disk", "Handler.finish > net.py:Disk.sync",
				"Handler.setup > pure.py:Buffer low",
			},
		},
		{
			name: "rust super", in: "src/format/strftime.rs",
			files: map[string]string{
				"Cargo.toml":        "[package]\nname = \"x\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
				"src/lib.rs":        "pub mod format;\npub use format::strftime::pad;\n",
				"src/format/mod.rs": "pub mod strftime;\npub fn num0() -> i32 {\n    1\n}\n",
				"src/other.rs":      "pub fn num0() -> i32 {\n    2\n}\n",
				"src/format/strftime.rs": `use super::num0;

pub fn pad() -> i32 {
    num0()
}

mod tests {
    use crate::format::num0;
    use crate::pad;

    fn t() {
        pad();
        num0();
    }
}
`,
			},
			want: []string{
				"pad > src/format/mod.rs:num0", "t > src/format/mod.rs:num0", "t > src/format/strftime.rs:pad",
			},
		},
		{
			name: "rust", in: "src/main.rs",
			files: map[string]string{
				"Cargo.toml":   "[package]\nname = \"x\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
				"src/other.rs": "pub fn fmt() -> i32 {\n    2\n}\n\npub fn run() -> i32 {\n    5\n}\n",
				"src/util.rs":  "pub fn fmt() -> i32 {\n    1\n}\n",
				"src/main.rs": `mod other;
mod util;
use util::fmt;

fn run() -> i32 {
    3
}

fn d() -> i32 {
    fmt()
}

fn i() -> i32 {
    use other::fmt;
    fmt()
}

fn j() -> i32 {
    use other::run;
    run()
}

fn k() -> i32 {
    {
        use other::fmt as f;
        f();
    }
    use util::fmt as f;
    f()
}

fn main() {
    run();
}

mod tests {
    use super::run;
    fn t() {
        run();
    }
}
`,
			},
			want: []string{
				"d > src/util.rs:fmt", "i > src/other.rs:fmt", "j > src/other.rs:run",
				"k > src/other.rs:fmt", "k > src/util.rs:fmt", "main > src/main.rs:run", "t > src/main.rs:run",
			},
		},
		{
			name: "elixir", in: "lib/c.ex",
			files: map[string]string{
				"lib/a.ex": "defmodule App.A.User do\n  def go(x), do: x\nend\n",
				"lib/b.ex": "defmodule App.B.User do\n  def go(x), do: x\nend\n",
				"lib/c.ex": `defmodule App.C do
  def one(x) do
    alias App.A.User
    User.go(x)
  end

  def two(x) do
    alias App.B.User
    User.go(x)
  end

  def three(x) do
    import App.B.User
    go(x)
  end

  def four(x) do
    import App.A.User
    go(x)
  end
end

defmodule App.D do
  alias App.B.User, as: U

  def five(x) do
    U.go(x)
  end
end
`,
			},
			want: []string{
				"App.C.one > lib/a.ex:App.A.User.go", "App.C.two > lib/b.ex:App.B.User.go",
				"App.C.three > lib/b.ex:App.B.User.go", "App.C.four > lib/a.ex:App.A.User.go",
				"App.D.five > lib/b.ex:App.B.User.go",
			},
		},
		{
			name: "lua", in: "main.lua",
			files: map[string]string{
				"a.lua": "local M = {}\nfunction M.send() end\nreturn M\n",
				"b.lua": "local M = {}\nfunction M.send() end\nreturn M\n",
				"main.lua": `local function one()
  local m = require("a")
  m.send()
end

local function two()
  local m = require("b")
  m.send()
end
`,
			},
			want: []string{"one > a.lua:send", "two > b.lua:send"},
		},
		{
			name: "ocaml", in: "main.ml",
			files: map[string]string{
				"alpha.ml": "let send () = 1\n",
				"beta.ml":  "let send () = 2\n",
				"main.ml": `module One = struct
  module M = Alpha
  let f () = M.send ()
end

module Two = struct
  module M = Beta
  let g () = M.send ()
end

module Three = struct
  open Beta
  let h () = send ()
end

module Four = struct
  open Alpha
  let i () = send ()
end
`,
			},
			want: []string{
				"One.f > alpha.ml:send", "Two.g > beta.ml:send", "Three.h > beta.ml:send", "Four.i > alpha.ml:send",
			},
		},
		{
			name: "javascript require", in: "use.js",
			files: map[string]string{
				"a.js": "function send() {}\nmodule.exports = { send };\n",
				"b.js": "function send() {}\nmodule.exports = { send };\n",
				"use.js": `function one() { const { send } = require("./a"); send(); }
function two() { const { send } = require("./b"); send(); }
function three() { const m = require("./b"); m.send(); }
function four() { const m = require("./a"); m.send(); }
function send() {}
function five() { send(); }
`,
			},
			want: []string{
				"one > a.js:send", "two > b.js:send", "three > b.js:send", "four > a.js:send", "five > use.js:send",
			},
		},
	})
}

// TestLocalValueHidesFunction: a call of a name a parameter, a loop or a block
// binds to a value reaches no definition, and the same name before or outside
// that declaration still means the function outside.
func TestLocalValueHidesFunction(t *testing.T) {
	runScopeCases(t, []scopeCase{
		{
			name: "rust", in: "src/main.rs",
			files: map[string]string{"src/main.rs": `fn run() -> i32 { 3 }
fn other() -> i32 { 4 }

fn before() {
    run();
    let run = || 1;
    run();
}

fn block() {
    {
        let run = || 1;
        run();
    }
    run();
}

fn own_value() {
    let run = run();
}

fn looped(fs: Vec<fn()>) {
    for run in fs { run(); }
    run();
}

fn matched(v: Option<fn()>) {
    if let Some(run) = v { run(); } else { run(); }
    match v { Some(other) => other(), None => { other(); } }
}

fn item() {
    let run = 1;
    fn nested() { run(); }
}

fn param(run: impl Fn()) {
    run();
}
`},
			want: []string{
				"before > src/main.rs:run", "block > src/main.rs:run", "own_value > src/main.rs:run",
				"looped > src/main.rs:run", "matched > src/main.rs:run", "matched > src/main.rs:other",
				"item.<locals>.nested > src/main.rs:run",
			},
		},
		{
			name: "typescript", in: "use.ts",
			files: map[string]string{
				"a.ts": "export function send() {}\nexport function mk() {}\nexport function real() {}\n",
				"use.ts": `import { send, mk, real as snd } from "./a";

export function loop(fs: any[]) { for (const send of fs) send(); send(); }
export function caught() { try { mk(); } catch (mk) { mk(); } }
export function alias() { const snd = useIt(() => 2); snd(); }
export function outer() { { const snd = mk; snd(); } snd(); }
export function hoisted() { send(); if (send) { var send = 3; } }
export function param({ send }: any, [mk]: any) { send(); mk(); }
export function counted() { for (let send = 0; ; ) { send(); } }
export function closure() { const send = () => 2; send(); }
`,
			},
			want: []string{
				"loop > a.ts:send", "caught > a.ts:mk", "outer > a.ts:real",
				"closure > use.ts:closure.<locals>.send",
			},
		},
		{
			name: "go", in: "a.go",
			files: map[string]string{
				"go.mod": "module x\n\ngo 1.22\n",
				"a.go": `package a

func run()  {}
func stop() {}

func ranged(fs []func()) {
	for _, run := range fs {
		run()
	}
	run()
}

func assigned(fs []func()) {
	var run func()
	for _, run = range fs {
		run()
	}
}

func switched(x any) {
	switch run := x.(type) {
	case func():
		run()
	}
	run()
}

func selected(ch chan func()) {
	select {
	case run := <-ch:
		run()
	case stop, ok := <-ch:
		_ = ok
		stop()
	}
	run()
	stop()
}

func scoped() {
	run()
	if run := pick(); run != nil {
		run()
	}
	run()
	run, n := pick(), 1
	_ = n
	run()
}

func pick() func() { return nil }

func literal() {
	stop := func() {}
	stop()
}
`,
			},
			want: []string{
				"ranged > a.go:run", "switched > a.go:run", "selected > a.go:run", "selected > a.go:stop",
				"scoped > a.go:run", "scoped > a.go:pick",
			},
		},
		{
			name: "cpp", in: "a.cpp",
			files: map[string]string{"a.cpp": `void run() {}
void stop() {}

void ranged(int gs) {
  for (auto& run : gs) { run(); }
  run();
}

void lambda() {
  run();
  auto run = [&](int stop) { stop(); };
  run(1);
  stop();
}

void caught() {
  try { stop(); } catch (const E& stop) { stop(); }
}

void bound(int p) {
  { auto [run, x] = p; run(); }
  if (auto stop = p) { stop(); }
  run();
}

void declared() {
  void stop();
  stop();
}
`},
			want: []string{
				"ranged > a.cpp:run", "lambda > a.cpp:run", "lambda > a.cpp:stop", "caught > a.cpp:stop",
				"bound > a.cpp:run", "declared > a.cpp:stop",
			},
		},
		{
			name: "scala", in: "a.scala",
			files: map[string]string{"a.scala": `object O {
  def run(): Int = 1
  def stop(): Int = 2

  def looped(gs: List[() => Int]) = {
    for (run <- gs) run()
    run()
  }

  def matched(v: Any) = {
    v match {
      case Some(run) => run()
      case _ => run()
    }
  }

  def lambda() = {
    val f = (run: () => Int) => run()
    { val stop = pick(); stop() }
    stop()
  }

  def pick(): () => Int = null
}
`},
			want: []string{
				"O.looped > a.scala:O.run", "O.matched > a.scala:O.run", "O.lambda > a.scala:O.stop", "O.lambda > a.scala:O.pick",
			},
		},
		{
			name: "r", in: "a.R",
			files: map[string]string{"a.R": `run <- function() 1
stop_all <- function() 2

param <- function(run, stop_all = TRUE) {
  run()
  stop_all()
}

looped <- function(gs) {
  run()
  for (run in gs) run()
}

assigned <- function() {
  run()
  run <- make()
  run()
  stop_all <- 3
  stop_all()
}

inner <- function() {
  sapply(1:3, function(run) run())
  run()
}
`},
			want: []string{
				"param > a.R:stop_all", "looped > a.R:run", "assigned > a.R:run", "assigned > a.R:stop_all", "inner > a.R:run",
			},
		},
		{
			name: "lua", in: "a.lua",
			files: map[string]string{"a.lua": `local function run() end
local function stop() end

local function looped(hs)
  for _, run in ipairs(hs) do run() end
  for stop = 1, 3 do stop() end
  run()
end

local function param(run)
  run()
  stop()
end

local function block()
  do
    local run = make()
    run()
  end
  run()
  local function stop() end
  stop()
end

local function cached()
  local run = run
  run()
end

local function assigned()
  local stop = 1
  function stop() end
  stop()
end
`},
			want: []string{
				"looped > a.lua:run", "param > a.lua:stop", "block > a.lua:run", "block > a.lua:block.<locals>.stop",
				"cached > a.lua:run", "assigned > a.lua:assigned.<locals>.stop",
			},
		},
	})
}

// TestDefinitionsOfAnonymousFunctions: two anonymous functions that define one
// name define two things, and each body reaches its own.
func TestDefinitionsOfAnonymousFunctions(t *testing.T) {
	runScopeCases(t, []scopeCase{
		{
			name: "typescript", in: "a.test.ts",
			files: map[string]string{
				"lib.ts": "export function helper() {}\n",
				"a.test.ts": `import { helper } from "./lib";

function one() {
  it("a", () => {
    class Foo { go() {} }
    const f = new Foo();
    f.go();
  });
  it("b", () => {
    class Foo { go() {} }
    const f = new Foo();
    f.go();
    function helper() {}
    helper();
  });
  helper();
}

const Tabs = forwardRef((p) => { function pick() {} pick(); });
const List = forwardRef((p) => { function pick() {} pick(); });

it("c", () => {
  function solo() {}
  solo();
});
`,
			},
			want: []string{
				"one > a.test.ts:one.<locals>.<it>.<locals>.Foo", "one > a.test.ts:one.<locals>.<it>.<locals>.Foo.go",
				"one > a.test.ts:one.<locals>.<it#2>.<locals>.Foo", "one > a.test.ts:one.<locals>.<it#2>.<locals>.Foo.go",
				"one > a.test.ts:one.<locals>.<it#2>.<locals>.helper", "one > lib.ts:helper",
				"Tabs > a.test.ts:Tabs.<locals>.pick", "List > a.test.ts:List.<locals>.pick",
				"(top level) > a.test.ts:solo",
			},
		},
		{
			name: "javascript bundle", in: "bundle.js",
			files: map[string]string{"bundle.js": `var one = wrap({ "one"(exports) {
  function Bag() { this.put(0); }
  Bag.prototype.put = function (x) {};
  exports.fill = function fill() { var b = new Bag(); b.put(1); };
} });
var two = wrap({ "two"(exports) {
  function Bag() {}
  Bag.prototype.put = function (x) {};
  exports.fill = function fill() { var b = new Bag(); b.put(2); };
} });
`},
			want: []string{
				"one.<locals>.Bag > bundle.js:one.<locals>.Bag.put",
				"(top level) > bundle.js:one.<locals>.Bag", "(top level) > bundle.js:one.<locals>.Bag.put",
				"(top level) > bundle.js:two.<locals>.Bag", "(top level) > bundle.js:two.<locals>.Bag.put",
			},
		},
		{
			name: "dart", in: "lib/a.dart",
			files: map[string]string{"lib/a.dart": `class S {
  int build(int n) {
    int row(int i) { return i; }
    return row(n);
  }

  int paint(int n) {
    int row(int i) { return i + 1; }
    return row(n);
  }

  int row() { return 0; }

  int plain() { return row(); }
}
`},
			want: []string{
				"S.build > lib/a.dart:S.build.<locals>.row", "S.paint > lib/a.dart:S.paint.<locals>.row",
				"S.plain > lib/a.dart:S.row",
			},
		},
	})
}

// TestOneDestructuredRequire: a module that one name is taken from is an
// import as much as one that two are.
func TestOneDestructuredRequire(t *testing.T) {
	runScopeCases(t, []scopeCase{{
		name: "javascript", in: "use.js",
		files: map[string]string{
			"a.js": "function send() {}\nfunction stop() {}\nmodule.exports = { send, stop };\n",
			"use.js": `const { send } = require("./a");
const { stop: halt } = require("./a");
function one() { send(); }
function two() { halt(); }
function three() { const { stop } = require("./a"); stop(); }
function four(send) { send(); }
`,
		},
		want: []string{"one > a.js:send", "two > a.js:stop", "three > a.js:stop"},
	}})
}
