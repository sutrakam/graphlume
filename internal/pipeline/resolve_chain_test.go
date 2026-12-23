package pipeline

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// chainFixture is one language's fluent chain: `newReq()` returns a
// ReqBuilder, whose set and done return a ReqBuilder and a Req. GroupBuilder
// declares set and done too, so the method name alone chooses nothing; only
// the return type of each link says which set and which done are called.
type chainFixture struct {
	lang  string
	files map[string]string
	// caller is the FQN suffix of the function making the chain; req and
	// group prefix the FQN suffix of the two builders' methods.
	caller, req, group string
	// unbound is the FQN suffix of a function whose chain starts from a call
	// nothing in the repository defines: no link of it may bind to either builder at high.
	unbound string
}

var chainFixtures = []chainFixture{
	{
		lang: "go",
		files: map[string]string{
			"go.mod": "module example.com/app\n\ngo 1.22\n",
			"req.go": `package app

type ReqBuilder struct{}
type Req struct{}

func newReq() *ReqBuilder { return &ReqBuilder{} }
func (b *ReqBuilder) set(n int) *ReqBuilder { return b }
func (b *ReqBuilder) done() *Req { return &Req{} }
`,
			"group.go": `package app

type GroupBuilder struct{}

func (b *GroupBuilder) set(n int) *GroupBuilder { return b }
func (b *GroupBuilder) done() *GroupBuilder { return b }
`,
			"use.go": `package app

func build() *Req {
	return newReq().
		set(1).set(3).
		done()
}

func viaVar() *Req {
	b := newReq().set(2)
	return b.done()
}

func lost() {
	elsewhere().set(1).done()
}
`,
		},
		caller: "use.go:build", req: "ReqBuilder.", group: "GroupBuilder.", unbound: "use.go:lost",
	},
	{
		lang: "java",
		files: map[string]string{
			"src/app/ReqBuilder.java": `package app;
public class ReqBuilder {
  public static ReqBuilder newReq() { return new ReqBuilder(); }
  public ReqBuilder set(int n) { return this; }
  public Req done() { return new Req(); }
}
`,
			"src/app/Req.java":          "package app;\npublic class Req {}\n",
			"src/app/GroupBuilder.java": "package app;\npublic class GroupBuilder {\n  public GroupBuilder set(int n) { return this; }\n  public GroupBuilder done() { return this; }\n}\n",
			"src/app/Use.java": `package app;
public class Use {
  Req build() {
    return ReqBuilder.newReq()
        .set(1)
        .set(3)
        .done();
  }
  Req viaVar() {
    var b = ReqBuilder.newReq().set(2);
    return b.done();
  }
  void lost() { elsewhere().set(1).done(); }
}
`,
		},
		caller: "Use.build", req: "ReqBuilder.", group: "GroupBuilder.", unbound: "Use.lost",
	},
	{
		lang: "c_sharp",
		files: map[string]string{
			"ReqBuilder.cs": `namespace App {
public class Req {}
public class ReqBuilder {
  public static ReqBuilder NewReq() { return new ReqBuilder(); }
  public ReqBuilder Set(int n) { return this; }
  public Req Done() { return new Req(); }
}
}
`,
			"GroupBuilder.cs": "namespace App {\npublic class GroupBuilder {\n  public GroupBuilder Set(int n) { return this; }\n  public GroupBuilder Done() { return this; }\n}\n}\n",
			"Use.cs": `namespace App {
public class Use {
  Req Build() {
    return ReqBuilder.NewReq()
        .Set(1)
        .Done();
  }
  Req ViaVar() {
    var b = ReqBuilder.NewReq().Set(2);
    return b.Done();
  }
  void Lost() { Elsewhere().Set(1).Done(); }
}
}
`,
		},
		caller: "Use.Build", req: "ReqBuilder.", group: "GroupBuilder.", unbound: "Use.Lost",
	},
	{
		lang: "typescript",
		files: map[string]string{
			"req.ts": `export class Req {}
export class ReqBuilder {
  set(n: number): ReqBuilder { return this; }
  done(): Req { return new Req(); }
}
export function newReq(): ReqBuilder { return new ReqBuilder(); }
`,
			"group.ts": "export class GroupBuilder {\n  set(n: number): GroupBuilder { return this; }\n  done(): GroupBuilder { return this; }\n}\n",
			"use.ts": `import { newReq, Req } from './req';
declare function elsewhere(): any;
export function build(): Req {
  return newReq()
    .set(1)
    .done();
}
export function viaVar(): Req {
  const b = newReq().set(2);
  return b.done();
}
export function lost(): void { elsewhere().set(1).done(); }
`,
		},
		caller: "use.ts:build", req: "ReqBuilder.", group: "GroupBuilder.", unbound: "use.ts:lost",
	},
	{
		lang: "php",
		files: map[string]string{
			"src/ReqBuilder.php": `<?php
namespace App;
class ReqBuilder {
  public static function newReq(): ReqBuilder { return new ReqBuilder(); }
  public function set(int $n): ReqBuilder { return $this; }
  public function done(): Req { return new Req(); }
}
`,
			"src/Req.php":          "<?php\nnamespace App;\nclass Req {}\n",
			"src/GroupBuilder.php": "<?php\nnamespace App;\nclass GroupBuilder {\n  public function set(int $n): GroupBuilder { return $this; }\n  public function done(): GroupBuilder { return $this; }\n}\n",
			"src/Use.php": `<?php
namespace App;
class UseIt {
  public function build(): Req {
    return ReqBuilder::newReq()
      ->set(1)
      ->done();
  }
  public function viaVar(): Req {
    $b = ReqBuilder::newReq()->set(2);
    return $b->done();
  }
  public function lost(): void { elsewhere()->set(1)->done(); }
}
`,
		},
		caller: "UseIt.build", req: "ReqBuilder.", group: "GroupBuilder.", unbound: "UseIt.lost",
	},
	{
		lang: "kotlin",
		files: map[string]string{
			"src/app/Req.kt": `package app
class Req
class ReqBuilder {
    fun set(n: Int): ReqBuilder = this
    fun done(): Req = Req()
}
fun newReq(): ReqBuilder = ReqBuilder()
`,
			"src/app/Group.kt": "package app\nclass GroupBuilder {\n    fun set(n: Int): GroupBuilder = this\n    fun done(): GroupBuilder = this\n}\n",
			"src/app/Use.kt": `package app
fun build(): Req {
    return newReq()
        .set(1)
        .done()
}
fun viaVar(): Req {
    val b = newReq().set(2)
    return b.done()
}
fun lost() { elsewhere().set(1).done() }
`,
		},
		caller: "Use.kt:build", req: "ReqBuilder.", group: "GroupBuilder.", unbound: "Use.kt:lost",
	},
	{
		lang: "rust",
		files: map[string]string{
			"Cargo.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n",
			"src/req.rs": `pub struct Req;
pub struct ReqBuilder;
pub fn new_req() -> ReqBuilder { ReqBuilder }
impl ReqBuilder {
    pub fn set(self, n: i32) -> ReqBuilder { self }
    pub fn done(self) -> Req { Req }
}
`,
			"src/group.rs": "pub struct GroupBuilder;\nimpl GroupBuilder {\n    pub fn set(self, n: i32) -> GroupBuilder { self }\n    pub fn done(self) -> GroupBuilder { self }\n}\n",
			"src/lib.rs": `mod req;
mod group;
use crate::req::{new_req, Req};
pub fn build() -> Req {
    new_req()
        .set(1)
        .done()
}
pub fn via_var() -> Req {
    let b = new_req().set(2);
    b.done()
}
pub fn lost() { elsewhere().set(1).done(); }
`,
		},
		caller: "lib.rs:build", req: "ReqBuilder.", group: "GroupBuilder.", unbound: "lib.rs:lost",
	},
	{
		lang: "python",
		files: map[string]string{
			"app/req.py": `class Req:
    pass

class ReqBuilder:
    def set(self, n: int) -> "ReqBuilder":
        return self
    def done(self) -> Req:
        return Req()

def new_req() -> ReqBuilder:
    return ReqBuilder()
`,
			"app/group.py": "class GroupBuilder:\n    def set(self, n: int) -> \"GroupBuilder\":\n        return self\n    def done(self) -> \"GroupBuilder\":\n        return self\n",
			"app/use.py": `from app.req import new_req

def build():
    return (new_req()
        .set(1)
        .done())

def via_var():
    b = new_req().set(2)
    return b.done()

def lost():
    elsewhere().set(1).done()
`,
		},
		caller: "use.py:build", req: "ReqBuilder.", group: "GroupBuilder.", unbound: "use.py:lost",
	},
}

// TestCallChainsAreTypedLinkByLink checks the one rule shared by every
// language that declares return types: a call on the value of another call is
// a call on the type that call declares it returns, link by link, at any
// length and across lines; a variable assigned from a chain has the type of
// its last link; and a chain whose first link binds nothing types nothing.
func TestCallChainsAreTypedLinkByLink(t *testing.T) {
	for _, f := range chainFixtures {
		t.Run(f.lang, func(t *testing.T) {
			got := langEdges(t, f.files)
			calls := func(src, dst string) []langEdge {
				var out []langEdge
				for _, e := range got {
					if e.Kind == model.EdgeCalls && strings.HasSuffix(e.Src, src) && strings.Contains(e.Dst, dst) {
						out = append(out, e)
					}
				}
				return out
			}
			strong := func(es []langEdge) bool {
				for _, e := range es {
					if e.Confidence == model.ConfidenceHigh || e.Confidence == model.ConfidenceExact || e.Confidence == model.ConfidenceMedium {
						return true
					}
				}
				return false
			}
			viaVar := strings.Replace(f.caller, "build", "viaVar", 1)
			if f.lang == "rust" || f.lang == "python" {
				viaVar = strings.Replace(f.caller, "build", "via_var", 1)
			}
			if f.lang == "c_sharp" {
				viaVar = strings.Replace(f.caller, "Build", "ViaVar", 1)
			}
			for _, m := range []string{"set", "done"} {
				name := m
				if f.lang == "c_sharp" {
					name = strings.ToUpper(m[:1]) + m[1:]
				}
				if es := calls(f.caller, f.req+name); !strong(es) {
					t.Errorf("%s: %s -> %s%s not bound at medium or better; got %v", f.lang, f.caller, f.req, name, es)
				}
				if es := calls(f.caller, f.group+name); strong(es) {
					t.Errorf("%s: %s -> %s%s bound by name alone: %v", f.lang, f.caller, f.group, name, es)
				}
			}
			done := "done"
			if f.lang == "c_sharp" {
				done = "Done"
			}
			if es := calls(viaVar, f.req+done); !strong(es) {
				t.Errorf("%s: %s -> %s%s (variable from a chain) not bound; got %v", f.lang, viaVar, f.req, done, es)
			}
			for _, e := range got {
				if e.Kind == model.EdgeCalls && strings.HasSuffix(e.Src, f.unbound) &&
					(strings.Contains(e.Dst, f.req) || strings.Contains(e.Dst, f.group)) &&
					(e.Confidence == model.ConfidenceHigh || e.Confidence == model.ConfidenceExact) {
					t.Errorf("%s: chain from an unknown call bound at %s: %v", f.lang, e.Confidence, e)
				}
			}
		})
	}
}
