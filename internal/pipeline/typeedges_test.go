package pipeline

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// edgeSpec is one line of a fixture's expectation: "src -> dst", each a suffix
// of a symbol's name, optionally led by the edge's kind.
type edgeSpec string

func (s edgeSpec) matches(e langEdge) bool {
	text := string(s)
	if kind, rest, ok := strings.Cut(text, ": "); ok {
		if string(e.Kind) != kind {
			return false
		}
		text = rest
	}
	src, dst, _ := strings.Cut(text, " -> ")
	return strings.HasSuffix(e.Src, src) && strings.HasSuffix(e.Dst, dst)
}

// checkEdges asserts that a tree gives each edge of want at high or better,
// and gives none of deny above low. A type that uses itself is no wrong edge.
func checkEdges(t *testing.T, files map[string]string, want, deny []edgeSpec) []langEdge {
	t.Helper()
	got := langEdges(t, files)
	for _, w := range want {
		best := model.Confidence("")
		for _, e := range got {
			if w.matches(e) && (best == "" || e.Confidence.AtLeast(best)) {
				best = e.Confidence
			}
		}
		if best == "" {
			t.Errorf("missing %s", w)
		} else if !best.AtLeast(model.ConfidenceHigh) {
			t.Errorf("%s is %s, want high", w, best)
		}
	}
	for _, d := range deny {
		for _, e := range got {
			if strings.HasPrefix(e.Src, e.Dst+".") {
				continue // a type's own use of itself
			}
			if d.matches(e) && e.Confidence.AtLeast(model.ConfidenceMedium) {
				t.Errorf("wrong edge %s: %s -> %s, %s (%s)", d, e.Src, e.Dst, e.Confidence, e.Reason)
			}
		}
	}
	if t.Failed() {
		for _, e := range got {
			t.Logf("got %s %s -> %s:%d %s (%s)", e.Kind, e.Src, e.Dst, e.DstLine, e.Confidence, e.Reason)
		}
	}
	return got
}

// langSymbols indexes a tree and returns every symbol of it.
func langSymbols(t *testing.T, files map[string]string) []model.Symbol {
	t.Helper()
	root := t.TempDir()
	writeTree(t, root, files)
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	syms, err := reg.Symbols(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return syms
}

func TestSwiftConformanceToAnExtendedProtocol(t *testing.T) {
	checkEdges(t, map[string]string{
		"Sources/App/P.swift":    "protocol Store {\n    func save()\n}\n",
		"Sources/App/PExt.swift": "extension Store {\n    func flush() {}\n}\n",
		"Sources/App/M.swift":    "struct MemStore: Store {\n    func save() {}\n}\n",
	}, []edgeSpec{"IMPLEMENTS: MemStore -> P.swift:Store"}, []edgeSpec{"MemStore -> PExt.swift:Store"})
}

func TestKotlinDelegatedInterface(t *testing.T) {
	checkEdges(t, map[string]string{
		"a.kt": `package a

interface Repo {
    fun close()
}

open class Base

class L1(private val inner: Repo) : Repo by inner {
    fun x() {}
}

class L2(inner: Repo) : Base(), Repo by inner
`,
	}, []edgeSpec{"IMPLEMENTS: L1 -> Repo", "IMPLEMENTS: L2 -> Repo", "EXTENDS: L2 -> Base"}, nil)
}

func TestCppPureVirtualIsAMethod(t *testing.T) {
	checkEdges(t, map[string]string{
		"i.h": `class IRepo {
public:
    virtual int find(int id) = 0;
    virtual ~IRepo() {}
    virtual const char* name() const = 0;
    virtual IRepo& self() = 0;
    int limit = 0;
};
`,
		"a.cpp": `#include "i.h"
int use(IRepo* p) {
    p->name();
    p->self();
    return p->find(2);
}
`,
	}, []edgeSpec{"use -> IRepo.find", "use -> IRepo.name", "use -> IRepo.self"}, nil)
}

func TestTypeScriptTypesThroughABarrel(t *testing.T) {
	checkEdges(t, map[string]string{
		"lib/db.ts":    "export class BaseRepo { find() {} }\nexport interface Shape { area(): number }\n",
		"lib/named.ts": "export class Named { go() {} }\n",
		"lib/index.ts": "export * from \"./db\";\nexport { Named } from \"./named\";\n",
		"other/db.ts":  "export class BaseRepo { find() {} }\nexport interface Shape { area(): number }\n",
		"a.ts": `import { BaseRepo, Named, type Shape } from "./lib";
import { Gone } from "outside";
export class A extends BaseRepo implements Shape {
  area() { return 1; }
}
export class B extends Named {}
export class C extends Gone {}
export function f(s: Shape) { s.area(); }
`,
		"gone.ts": "export class Gone {}\n",
	}, []edgeSpec{
		"EXTENDS: A -> lib/db.ts:BaseRepo", "IMPLEMENTS: A -> lib/db.ts:Shape", "EXTENDS: B -> lib/named.ts:Named",
		"CALLS: f -> lib/db.ts:Shape.area",
	}, []edgeSpec{"EXTENDS: C -> Gone", " -> other/db.ts:BaseRepo", " -> other/db.ts:Shape"})
}

// TestTypesUnderAnotherName covers a type a file knows under another name, in
// each language, with a namesake of the target and, where the name could be a
// type of its own, a type that has it.
func TestTypesUnderAnotherName(t *testing.T) {
	for _, tc := range []struct {
		name       string
		files      map[string]string
		want, deny []edgeSpec
	}{
		{"typescript", map[string]string{
			"src/one.ts":   "export class Repo { save() {} static make() {} }\n",
			"src/two.ts":   "export class Repo { save() {} static make() {} }\n",
			"src/third.ts": "export class R2 { save() {} static make() {} }\n",
			"src/use.ts": `import { Repo as R2 } from "./two";
import { Repo } from "./two";
type RA = Repo;
export class U {
  constructor(private f: RA, private g: R2) {}
  a(r: R2) { r.save(); }
  b() { const r = new R2(); r.save(); }
  c(r: RA) { r.save(); }
  d() { this.f.save(); }
  e() { this.g.save(); }
  h() { R2.make(); }
  i(r: Repo) { r.save(); }
}
export class S extends R2 {}
`,
		}, []edgeSpec{
			"CALLS: U.a -> two.ts:Repo.save", "CALLS: U.b -> two.ts:Repo.save", "INSTANTIATES: U.b -> two.ts:Repo",
			"CALLS: U.c -> two.ts:Repo.save", "CALLS: U.d -> two.ts:Repo.save", "CALLS: U.e -> two.ts:Repo.save",
			"CALLS: U.h -> two.ts:Repo.make", "CALLS: U.i -> two.ts:Repo.save", "EXTENDS: S -> two.ts:Repo",
		}, []edgeSpec{" -> one.ts:Repo.save", " -> third.ts:R2.save", " -> third.ts:R2", " -> one.ts:Repo"}},

		{"php", map[string]string{
			"src/Money.php": "<?php\nnamespace X;\nclass Money {\n    public static function zero(): self { return new self; }\n    public function add(): void {}\n}\n",
			"src/Other.php": "<?php\nnamespace Y;\nclass Money {\n    public static function zero(): self { return new self; }\n    public function add(): void {}\n}\nclass M { public function add(): void {} }\n",
			"src/fn.php":    "<?php\nnamespace A;\nfunction slug(string $s): string { return $s; }\nfunction only(string $s): string { return $s; }\n",
			"src/fn2.php":   "<?php\nnamespace B;\nfunction slug(string $s): string { return $s; }\n",
			"src/use.php": `<?php
namespace App;
use X\Money as M;
use function A\slug;
use function B\slug as sl;
use Vendor\Thing\Money as VM;
use function Vendor\only;
function u1() { $m = new M; $m->add(); }
function u2() { slug('a'); }
function u3() { \A\only('a'); }
function u4() { M::zero(); }
function u5(M $m) { $m->add(); }
class Sub extends M {}
function u6() { sl('a'); }
function u7() { $v = new VM; $v->add(); }
function u8() { \B\slug('a'); }
function u9() { only('a'); }
`,
		}, []edgeSpec{
			"INSTANTIATES: u1 -> Money.php:Money", "CALLS: u1 -> Money.php:Money.add", "CALLS: u2 -> fn.php:slug", "CALLS: u3 -> fn.php:only",
			"CALLS: u4 -> Money.php:Money.zero", "CALLS: u5 -> Money.php:Money.add", "EXTENDS: Sub -> Money.php:Money",
			"CALLS: u6 -> fn2.php:slug", "CALLS: u8 -> fn2.php:slug",
		}, []edgeSpec{" -> Other.php:M", " -> Other.php:M.add", "u7 -> Money", "u7 -> Money.add", "u9 -> only", "u2 -> fn2.php:slug", "u8 -> fn.php:slug"}},

		{"csharp", map[string]string{
			"One.cs": "namespace Cs.One { public class Repo { public void Save() {} public static void Make() {} } }\n",
			"Two.cs": "namespace Cs.Two { public class Repo { public void Save() {} public static void Make() {} } }\n",
			"Use.cs": `using RR = Cs.Two.Repo;
using Out = Vendor.Lib.Repo;
namespace Cs.App {
  public class U {
    private RR field;
    public void A(RR r) { r.Save(); }
    public void B() { var r = new RR(); r.Save(); }
    public void C() { RR.Make(); }
    public void D() { field.Save(); }
    public void E(Out o) { o.Save(); }
  }
  public class S : RR {}
}
`,
		}, []edgeSpec{
			"CALLS: U.A -> Two.cs:Repo.Save", "CALLS: U.B -> Two.cs:Repo.Save", "INSTANTIATES: U.B -> Two.cs:Repo",
			"CALLS: U.C -> Two.cs:Repo.Make", "CALLS: U.D -> Two.cs:Repo.Save", "EXTENDS: S -> Two.cs:Repo",
		}, []edgeSpec{" -> One.cs:Repo.Save", "U.E -> Repo.Save"}},

		{"scala", map[string]string{
			"one/Repo.scala": "package one\nclass Repo { def save(): Unit = () }\nobject Repo { def make(): Repo = new Repo }\n",
			"two/Repo.scala": "package two\nclass Repo { def save(): Unit = () }\nobject Repo { def make(): Repo = new Repo }\n",
			"app/Use.scala": `package app
import two.{Repo => R2}
class Use {
  type RB = two.Repo
  def a(r: R2): Unit = r.save()
  def b(): Unit = { val r = new R2; r.save() }
  def c(): Unit = R2.make()
  def d(r: RB): Unit = r.save()
}
class S extends R2
`,
		}, []edgeSpec{
			"CALLS: Use.a -> two/Repo.scala:Repo.save", "CALLS: Use.b -> two/Repo.scala:Repo.save", "CALLS: Use.c -> two/Repo.scala:Repo.make",
			"CALLS: Use.d -> two/Repo.scala:Repo.save", "EXTENDS: S -> two/Repo.scala:Repo",
		}, []edgeSpec{" -> one/Repo.scala:Repo.save", " -> one/Repo.scala:Repo"}},

		{"kotlin", map[string]string{
			"k1/Repo.kt": "package k1\n\nopen class Repo {\n    fun save() {}\n}\n",
			"k2/Repo.kt": "package k2\n\nopen class Repo {\n    fun save() {}\n}\n",
			"app/Use.kt": `package app

import k2.Repo as R2

class U(val f: R2) {
    fun a(r: R2) { r.save() }
    fun b() { val r = R2(); r.save() }
    fun d() { f.save() }
}

class S : R2()
`,
		}, []edgeSpec{
			"CALLS: U.a -> k2/Repo.kt:Repo.save", "CALLS: U.b -> k2/Repo.kt:Repo.save", "CALLS: U.d -> k2/Repo.kt:Repo.save",
			"EXTENDS: S -> k2/Repo.kt:Repo",
		}, []edgeSpec{" -> k1/Repo.kt:Repo.save", " -> k1/Repo.kt:Repo"}},

		{"swift", map[string]string{
			"Sources/App/One.swift": "class RepoOne { func save() {} }\nclass RepoTwo { func save() {} }\ntypealias RA = RepoTwo\n",
			"Sources/App/Use.swift": "class U {\n    func a(r: RA) { r.save() }\n    func b() { let r = RA(); r.save() }\n}\n",
		}, []edgeSpec{"CALLS: U.a -> RepoTwo.save", "CALLS: U.b -> RepoTwo.save"}, []edgeSpec{" -> RepoOne.save"}},

		{"go", map[string]string{
			"go.mod":  "module ex.com/a\n\ngo 1.22\n",
			"a1/a.go": "package a1\n\ntype Repo struct{}\n\nfunc (Repo) Save() {}\n",
			"b2/b.go": "package b2\n\ntype Repo struct{}\n\nfunc (Repo) Save() {}\n",
			"app/app.go": `package app

import "ex.com/a/b2"

type RA = b2.Repo

type New b2.Repo

func A(r RA)  { r.Save() }
func B()      { r := RA{}; r.Save() }
func N(n New) { n.Save() }
`,
		}, []edgeSpec{"CALLS: :A -> b2/b.go:Repo.Save", "CALLS: :B -> b2/b.go:Repo.Save"}, []edgeSpec{" -> a1/a.go:Repo.Save", ":N -> Repo.Save"}},

		{"rust", map[string]string{
			"Cargo.toml": "[package]\nname = \"ars\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
			"src/one.rs": "pub struct Repo;\nimpl Repo { pub fn new() -> Repo { Repo } pub fn save(&self) {} }\n",
			"src/two.rs": "pub struct Repo;\nimpl Repo { pub fn new() -> Repo { Repo } pub fn save(&self) {} }\n",
			"src/lib.rs": `pub mod one;
pub mod two;
use two::Repo as R2;
type RA = two::Repo;
pub fn a(r: R2) { r.save(); }
pub fn b() { let r = R2::new(); r.save(); }
pub fn c(r: RA) { r.save(); }
pub fn d() { let r = RA::new(); r.save(); }
`,
		}, []edgeSpec{
			"CALLS: :a -> two.rs:Repo.save", "CALLS: :b -> two.rs:Repo.new", "CALLS: :b -> two.rs:Repo.save",
			"CALLS: :c -> two.rs:Repo.save", "CALLS: :d -> two.rs:Repo.new", "CALLS: :d -> two.rs:Repo.save",
		}, []edgeSpec{" -> one.rs:Repo.save", " -> one.rs:Repo.new"}},
	} {
		t.Run(tc.name, func(t *testing.T) { checkEdges(t, tc.files, tc.want, tc.deny) })
	}
}

func TestSvelteSnippetHeaderIsNotACall(t *testing.T) {
	got := checkEdges(t, map[string]string{
		"B.svelte": `<script>
  let { data } = $props();
</script>
{#snippet leaf(n)}
  <li>{n.name}</li>
{/snippet}
{#snippet tree(n)}
  {#each n.kids as k}{@render tree(k)}{/each}
{/snippet}
{@render tree(data)}
{@render leaf(data)}
`,
	}, []edgeSpec{":tree -> :tree", ":B -> :tree", ":B -> :leaf"}, []edgeSpec{":leaf -> :leaf"})
	n := 0
	for _, e := range got {
		if edgeSpec(":tree -> :tree").matches(e) {
			n++
		}
	}
	if n != 1 {
		t.Errorf("tree calls itself once, got %d", n)
	}
}

func TestClojureMethodHeadsAreNotCalls(t *testing.T) {
	checkEdges(t, map[string]string{
		"src/app/p.clj": `(ns app.p)
(defn helper [f]
  (letfn [(helper [x] x)]
    (f 1)))
(defprotocol Store
  (save [this x])
  (load-all [this]))
(defrecord Mem [a]
  Store
  (save [this x] x)
  (load-all [this] (save this 1)))
(defn run [s] (save s 1))
`,
	}, []edgeSpec{"Mem -> save", "run -> save"},
		[]edgeSpec{"save -> save", "load-all -> load-all", "Mem -> load-all", "helper -> helper"})
}

func TestPHPFunctionOfTheNamespaceComesBeforeAnImport(t *testing.T) {
	checkEdges(t, map[string]string{
		"util.php": "<?php\nnamespace Util;\nfunction save() {}\n",
		"main.php": `<?php
namespace A {
    use function Util\save;
    function a() { save(); }
}
namespace B {
    function save() {}
    function b() { save(); }
}
`,
	}, []edgeSpec{"CALLS: a -> util.php:save", "CALLS: b -> main.php:save"}, []edgeSpec{"b -> util.php:save"})
}

func TestPHPBareCallStaysInItsNamespace(t *testing.T) {
	got := checkEdges(t, map[string]string{
		"lib.php": `<?php
namespace A {
    function f(): int { return g(); }
    function g(): int { return 1; }
}
namespace B {
    function g(): int { return 2; }
    function h(): int { return f(); }
    function k(): int { return g(); }
    function n(): int { return top(); }
}
namespace {
    function top(): int { return 1; }
    function m(): int { return g(); }
}
`,
	}, []edgeSpec{"f -> g", "k -> g", "n -> top"}, []edgeSpec{"h -> f", ":m -> g"})
	for _, e := range got {
		if edgeSpec("k -> g").matches(e) && e.DstLine != 7 || edgeSpec("f -> g").matches(e) && e.DstLine != 4 {
			t.Errorf("%s -> g at line %d", e.Src, e.DstLine)
		}
	}
}

func TestKotlinBareCallInALambdaWithAReceiver(t *testing.T) {
	checkEdges(t, map[string]string{
		"a.kt": `package a

fun scale() {}

fun free() {}

class Shape {
    fun scale() {}

    fun area() {}
}

fun a(s: Shape) { with(s) { scale() } }

fun b(s: Shape) { with(s) { free() } }

fun c(s: Shape) { s.apply { scale() } }

fun d(s: Shape) {
    s.run {
        listOf(1).forEach { area() }
    }
}

fun e(s: Shape) { s.also { scale() } }

fun g(s: Shape) { s.let { scale() } }

fun h() { Shape().apply { scale() } }

fun Shape.i() { scale() }

fun j(b: Shape.() -> Unit) {}

fun p() { scale() }
`,
		"b.kt": `package a

fun k() { j { scale() } }

fun m(x: Any) { with(x) { scale() } }
`,
	}, []edgeSpec{
		":a -> Shape.scale", ":b -> :free", ":c -> Shape.scale", ":d -> Shape.area", ":e -> :scale", ":g -> :scale",
		":h -> Shape.scale", ":i -> Shape.scale", ":p -> :scale",
	}, []edgeSpec{":a -> :scale", ":c -> :scale", ":h -> :scale", ":i -> :scale"})
	for _, e := range langEdges(t, map[string]string{
		"a.kt": "package a\n\nfun scale() {}\n\nclass Shape {\n    fun scale() {}\n}\n\nfun j(b: Shape.() -> Unit) {}\n\nfun k() { j { scale() } }\n\nfun m(x: Any) { with(x) { scale() } }\n",
	}) {
		if e.Confidence.AtLeast(model.ConfidenceHigh) && strings.HasSuffix(e.Dst, "scale") {
			t.Errorf("%s -> %s is %s where the lambda's receiver is not known", e.Src, e.Dst, e.Confidence)
		}
	}
}

func TestRubySuperIsPastAPrependedModule(t *testing.T) {
	checkEdges(t, map[string]string{
		"a.rb": `module Log
  def save
    super
  end
end
class Base
  def save; end
end
class Repo < Base
  prepend Log
  def save
    super
  end
end
class Inc < Base
  include Log
  def save
    super
  end
end
`,
	}, []edgeSpec{"IMPLEMENTS: Repo -> Log", "CALLS: Repo.save -> Base.save", "CALLS: Inc.save -> Log.save"},
		[]edgeSpec{"CALLS: Repo.save -> Log.save"})
}

func TestFSharpMembersBelongToTheirType(t *testing.T) {
	checkEdges(t, map[string]string{
		"a.fs": `module App.Main

type IRepo =
    abstract Find: int -> int

let fmt x = x

type Repo() =
    member this.Go() = this.Two()
    member this.Two() = fmt 1
    interface IRepo with
        member _.Find x = fmt x

type Other() =
    member this.Two() = fmt 2
    member x.Three() = x.Two()
`,
	}, []edgeSpec{"IMPLEMENTS: Main.Repo -> Main.IRepo", "CALLS: Repo.Go -> Repo.Two", "CALLS: Other.Three -> Other.Two", "CALLS: Repo.Two -> Main.fmt"},
		[]edgeSpec{"IMPLEMENTS: Two -> IRepo", "Repo.Go -> Other.Two"})
}

func TestDartCascadeCallsItsTarget(t *testing.T) {
	checkEdges(t, map[string]string{
		"a.dart": `class Repo {
  void open() {}
  void close() {}
  Repo add(int x) => this;
}
class Other {
  void open() {}
  void close() {}
}
void a(Repo repo) {
  repo..open()..close();
}
void b() {
  Repo()..open();
}
void e() {
  final r = Repo()..add(1);
  r.close();
}
class S {
  final Repo repo = Repo();
  void c() { repo..open()..add(1); }
  void d(Repo? q) { q?..open()..close(); }
}
`,
	}, []edgeSpec{
		"CALLS: a -> Repo.open", "CALLS: a -> Repo.close", "CALLS: b -> Repo.open", "CALLS: e -> Repo.add", "CALLS: e -> Repo.close",
		"CALLS: S.c -> Repo.open", "CALLS: S.c -> Repo.add", "CALLS: S.d -> Repo.open", "CALLS: S.d -> Repo.close",
	}, []edgeSpec{" -> Other.open", " -> Other.close"})
}

func TestScriptObjectMethodsAndNamespaces(t *testing.T) {
	checkEdges(t, map[string]string{
		"svc.js": `export const svc = {
  list() { return 1; },
  async get(id) { return id; },
  find: function () { return 2; },
};
const other = { list() { return 9; } };
export function run() { svc.list(); svc.get(1); svc.find(); }
export function oth() { other.list(); }
`,
		"use.js": `import { svc } from "./svc.js";
import * as all from "./svc.js";
export function u() { svc.list(); }
export function v() { all.svc.get(1); }
`,
		"ns.ts": `export namespace Fmt {
  export function money(n: number) { return pad(n); }
  function pad(n: number) { return n; }
}
export function n() { Fmt.money(1); }
`,
		"usens.ts": "import { Fmt } from \"./ns\";\nexport function m() { return Fmt.money(2); }\n",
		"far.ts":   "export function money() {}\n",
	}, []edgeSpec{
		"CALLS: run -> svc.list", "CALLS: run -> svc.get", "CALLS: run -> svc.find", "CALLS: oth -> other.list",
		"CALLS: u -> svc.list", "CALLS: v -> svc.get", "CALLS: :n -> ns.ts:money", "CALLS: m -> ns.ts:money",
	}, []edgeSpec{"run -> other.list", "u -> other.list", "oth -> svc.list", " -> far.ts:money"})
}

func TestScriptNamespaceMemberIsTheOneInIt(t *testing.T) {
	got := checkEdges(t, map[string]string{
		"a.ts": `namespace Fmt {
  export function money() {}
}
function money() {}
export function n() { Fmt.money(); }
export function o() { Other.money(); }
`,
	}, nil, nil)
	for _, e := range got {
		if e.Kind == model.EdgeCalls && strings.HasSuffix(e.Src, ":n") && e.DstLine != 2 {
			t.Errorf("Fmt.money() bound to line %d, want 2", e.DstLine)
		}
		if strings.HasSuffix(e.Src, ":o") && e.Confidence.AtLeast(model.ConfidenceHigh) {
			t.Errorf("Other.money() bound at %s to line %d; nothing declares Other", e.Confidence, e.DstLine)
		}
	}
}

func TestCompactConstructorAndIndexerHoldTheirCalls(t *testing.T) {
	checkEdges(t, map[string]string{
		"R.java": `package r;

public record R(int lo, int hi) {
  public R {
    check(lo, hi);
  }
  static void check(int a, int b) {}
}
`,
	}, []edgeSpec{"CALLS: R.R -> R.check"}, nil)
	checkEdges(t, map[string]string{
		"G.cs": `namespace N {
public class Grid {
  private int[] d = new int[3];
  public int this[int i] {
    get { return d[Check(i)]; }
    set { d[Check(i)] = value; }
  }
  int Check(int i) { return i; }
}
}
`,
	}, []edgeSpec{"CALLS: Grid.this[] -> Grid.Check"}, nil)
}

func TestLocalWithItsTypeWrittenInALoopOrPattern(t *testing.T) {
	checkEdges(t, map[string]string{
		"Use.java": `package d;

import java.util.*;

class Pt { int len() { return 1; } }

class Qt { int len() { return 2; } }

class Use {
  void a(List<Pt> ps) { for (Pt p : ps) p.len(); }
  void b(Object o) { if (o instanceof Pt p) p.len(); }
  void c(Object o) { if (!(o instanceof Pt p)) return; p.len(); }
  void d(Object o) { switch (o) { case Qt q -> q.len(); default -> {} } }
  void g(List<Pt> ps) { for (final Pt p : ps) { p.len(); } }
}
`,
	}, []edgeSpec{"Use.a -> Pt.len", "Use.b -> Pt.len", "Use.c -> Pt.len", "Use.d -> Qt.len", "Use.g -> Pt.len"},
		[]edgeSpec{"Use.a -> Qt.len", "Use.b -> Qt.len", "Use.c -> Qt.len", "Use.d -> Pt.len", "Use.g -> Qt.len"})
	checkEdges(t, map[string]string{
		"Use.cs": `using System.Collections.Generic;
namespace D {
class Pt { public int Len() { return 1; } }
class Qt { public int Len() { return 2; } }
class Use {
  void A(List<Pt> ps) { foreach (Pt p in ps) p.Len(); }
  void B(object o) { if (o is Qt q) q.Len(); }
}
}
`,
	}, []edgeSpec{"Use.A -> Pt.Len", "Use.B -> Qt.Len"}, []edgeSpec{"Use.A -> Qt.Len", "Use.B -> Pt.Len"})
	checkEdges(t, map[string]string{
		"a.cpp": `#include <vector>
struct Pt { int len() const { return 1; } };
struct Qt { int len() const { return 2; } };
int a(std::vector<Pt>& ps) { int n = 0; for (Pt& p : ps) n += p.len(); return n; }
int b(std::vector<Pt>& ps) { int n = 0; for (const Pt& p : ps) { n += p.len(); } return n; }
int d(std::vector<Pt*>& ps) { int n = 0; for (Pt* p : ps) n += p->len(); return n; }
`,
	}, []edgeSpec{":a -> Pt.len", ":b -> Pt.len", ":d -> Pt.len"}, []edgeSpec{" -> Qt.len"})
}

// A loop that states no type leaves the call as open as it was, whatever a loop
// before it said about a local of the same name.
func TestLoopWithNoWrittenTypeStatesNone(t *testing.T) {
	for _, e := range langEdges(t, map[string]string{
		"Use.java": `package d;

import java.util.*;

class Pt { int len() { return 1; } }

class Qt { int len() { return 2; } }

class Use {
  void a(List<Pt> ps, List<Qt> qs) {
    for (Pt p : ps) { }
    for (var p : qs) { p.len(); }
  }
}
`,
	}) {
		if e.Kind == model.EdgeCalls && strings.HasSuffix(e.Dst, "Pt.len") && e.Confidence.AtLeast(model.ConfidenceMedium) {
			t.Errorf("p.len() bound to %s at %s from another loop's p", e.Dst, e.Confidence)
		}
	}
}

func TestTransactSQLRoutinesAreDefined(t *testing.T) {
	want := map[string]string{"GetUser": "function", "SaveUser": "function", "FullName": "function", "Active": "class", "Plain Name": "function"}
	got := map[string]string{}
	for _, s := range langSymbols(t, map[string]string{
		"a.sql": `CREATE PROCEDURE [dbo].[GetUser]
  @Id INT
AS
BEGIN
  SET NOCOUNT ON;
  SELECT Id, Name FROM [dbo].[Users] WHERE Id = @Id;
  PRINT 'CREATE PROCEDURE quoted AS';
END
GO
CREATE OR ALTER PROCEDURE dbo.SaveUser @Id INT, @Name NVARCHAR(50) AS
BEGIN
  UPDATE dbo.Users SET Name = @Name WHERE Id = @Id;
END
GO
-- CREATE PROCEDURE commented AS
CREATE FUNCTION [dbo].[FullName](@Id INT) RETURNS NVARCHAR(100) AS
BEGIN
  RETURN (SELECT Name FROM Users WHERE Id = @Id);
END
GO
CREATE VIEW [dbo].[Active] AS SELECT * FROM [dbo].[Users];
GO
CREATE PROC [Plain Name] AS SELECT 1;
`,
	}) {
		if s.Kind == model.KindFunction || s.Kind == model.KindClass {
			got[s.Name] = string(s.Kind)
			if s.Name == "GetUser" && (s.Range.Start.Line != 1 || s.Range.End.Line != 8) {
				t.Errorf("GetUser spans %d-%d, want 1-8", s.Range.Start.Line, s.Range.End.Line)
			}
		}
	}
	for n, k := range want {
		if got[n] != k {
			t.Errorf("%s is %q, want %q", n, got[n], k)
		}
	}
	if len(got) != len(want) {
		t.Errorf("definitions = %v, want %v", got, want)
	}
}

func TestInlineScriptFunctionsOfAPage(t *testing.T) {
	checkEdges(t, map[string]string{
		"index.html": `<!doctype html>
<html><head><title>x</title>
<script type="application/json">{"function": 1}</script>
<script>
  function load() { draw(); }
  function draw() { return 1; }
</script>
</head>
<body>
<button onclick="load()">x</button>
<script type="module">
  function late() { draw(); }
</script>
<script type="text/template">function no() { draw(); }</script>
</body></html>
`,
		"app.js": "export function go() { load(); }\n",
	}, []edgeSpec{"CALLS: load -> draw", "CALLS: late -> draw", "CALLS: (top level) -> load"},
		[]edgeSpec{"no -> draw", "app.js:go -> load"})
}

func TestSolidityConstructorBodyCalls(t *testing.T) {
	checkEdges(t, map[string]string{
		"C.sol": `// SPDX-License-Identifier: MIT
pragma solidity ^0.8.0;
library L { function add(uint a, uint b) internal pure returns (uint) { return a + b; } }
contract Base { function setup() internal {} }
contract C is Base {
  constructor(uint a) { setup(); init(a); L.add(a, 1); }
  function init(uint a) internal {}
}
contract D { function init(uint a) internal {} }
`,
	}, []edgeSpec{"CALLS: C.constructor -> Base.setup", "CALLS: C.constructor -> C.init", "CALLS: C.constructor -> L.add"},
		[]edgeSpec{" -> D.init"})
}

// TestRustAliasKeepsItsOwnMembers: an associated type is no alias of the trait
// it shares a name with, a method of `impl Owned` is not looked for on another
// file's Dfa, and an alias declared once per platform stands for neither.
func TestRustAliasKeepsItsOwnMembers(t *testing.T) {
	checkEdges(t, map[string]string{
		"Cargo.toml": "[package]\nname = \"a\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
		"src/lib.rs": "pub mod dense;\npub mod onepass;\npub mod layer;\npub mod wire;\npub mod min;\npub mod teddy;\npub use dense::Dfa;\n",
		"src/dense.rs": `pub struct Dfa<T>(pub T);
pub type Owned = Dfa<Vec<u32>>;
impl<T> Dfa<T> {
    pub fn len(&self) -> usize { 0 }
}
impl Dfa<u8> {
    pub fn make() -> Self { Dfa(0) }
}
impl Owned {
    pub fn swap(&mut self) {}
}
`,
		"src/onepass.rs": `pub struct Dfa;
impl Dfa {
    pub fn swap(&mut self) {}
    pub fn only(&self) {}
}
`,
		"src/min.rs": `use crate::dense;
pub fn run(d: &mut dense::Owned) {
    d.swap();
    d.len();
}
`,
		"src/layer.rs": `pub trait Service {
    fn call(&self);
}
pub trait Layer {
    type Service;
}
pub struct Add<S> {
    inner: S,
}
pub struct Ext;
impl Layer for Ext {
    type Service = Add<u32>;
}
impl<S: Service> Service for Add<S> {
    fn call(&self) {
        self.inner.call()
    }
}
`,
		"src/teddy.rs": `use crate::onepass::Dfa;
pub fn find(_: Option<Dfa>) {
    crate::Dfa::make();
}
`,
		"src/wire.rs": `pub struct Le;
pub struct Be;
impl Le {
    pub fn put() {}
}
impl Be {
    pub fn put() {}
}
#[cfg(target_endian = "little")]
pub type Ne = Le;
#[cfg(target_endian = "big")]
pub type Ne = Be;
pub fn write() {
    Ne::put();
}
`,
	}, []edgeSpec{
		"CALLS: run -> src/dense.rs:Owned.swap", "CALLS: run -> src/dense.rs:Dfa.len",
	}, []edgeSpec{
		" -> src/onepass.rs:Dfa.swap", "INSTANTIATES: find -> src/onepass.rs:Dfa", "Add.call -> src/layer.rs:Add.call", "write -> src/wire.rs:Le.put", "write -> src/wire.rs:Be.put",
	})
}

// TestScriptObjectMethodHoldsItsLocals: a function written in a method of an
// object is named after the method, so the method's own calls still see it.
func TestScriptObjectMethodHoldsItsLocals(t *testing.T) {
	checkEdges(t, map[string]string{
		"r.ts": `export const router = {
  resolve(x: number) {
    const near = (n: number) => n + x;
    return near(1);
  },
  find: function (x: number) {
    const far = (n: number) => n - x;
    return far(1);
  },
};
`,
	}, []edgeSpec{
		"CALLS: router.resolve -> router.resolve.<locals>.near",
		"CALLS: router.find -> far",
	}, nil)
}

// TestAmbientModuleTypeStaysFound: a declaration file of the repository can
// describe a package that is not in it.
func TestAmbientModuleTypeStaysFound(t *testing.T) {
	got := langEdges(t, map[string]string{
		"tree.d.ts": "declare module \"tree\" {\n  export class Parser {\n    parse(s: string): void;\n  }\n}\n",
		"use.ts":    "import type { Parser } from \"tree\";\nexport function run(p: Parser) {\n  p.parse(\"\");\n}\n",
	})
	for _, e := range got {
		if edgeSpec("CALLS: run -> tree.d.ts:Parser.parse").matches(e) {
			return
		}
	}
	t.Errorf("run -> Parser.parse is not found: %v", got)
}

// TestCppTemplateParameterIsNoClass: a value whose type is a template's
// parameter is not of a class that has the parameter's name.
func TestCppTemplateParameterIsNoClass(t *testing.T) {
	checkEdges(t, map[string]string{
		"m.h": `class Describer {
 public:
  virtual void describe() = 0;
};
class Impl : public Describer {
 public:
  void describe() override {}
  void match() {}
};
template <class Impl>
class Poly {
 public:
  void run() { impl_.describe(); impl_.match(); }
 private:
  Impl impl_;
};
class Plain {
 public:
  void run() { impl_.match(); }
 private:
  Impl impl_;
};
`,
	}, []edgeSpec{"CALLS: Plain.run -> m.h:Impl.match"}, []edgeSpec{
		"Poly.run -> m.h:Impl.match", "Poly.run -> m.h:Impl.describe", "Poly.run -> m.h:Describer.describe",
	})
}

// TestLoopVariableStaysInItsLoop: a lambda's parameter, or a field, that has a
// loop variable's name is not of the type the loop writes.
func TestLoopVariableStaysInItsLoop(t *testing.T) {
	checkEdges(t, map[string]string{
		"A.java": `import java.util.List;
class Key { int id() { return 1; } boolean on() { return true; } }
class User { int id() { return 2; } boolean on() { return true; } }
class A {
  User x;
  int loop(List<Key> ks) { int n = 0; for (Key x : ks) n += x.id(); return n; }
  boolean after(List<Key> ks) { for (Key x : ks) { x.id(); } return x.on(); }
  long lambda(List<Key> ks, List<User> us) {
    for (Key t : ks) { t.id(); }
    return us.stream().filter(t -> t.on()).count() + us.stream().sorted((t, u) -> t.on() ? 1 : 0).count();
  }
}
`,
		"B.cs": `using System.Linq;
using System.Collections.Generic;
class Doc { public bool Live() { return true; } public int Size() { return 1; } }
class Tag { public bool Live() { return true; } }
class B {
  int Run(List<Doc> ds, List<Tag> ts) {
    foreach (Doc d in ds) { d.Size(); }
    return ts.Count(d => d.Live()) + ts.Count((d) => d.Live());
  }
}
`,
	}, []edgeSpec{
		"CALLS: A.loop -> A.java:Key.id", "CALLS: A.after -> A.java:User.on",
		"CALLS: A.lambda -> A.java:Key.id", "CALLS: B.Run -> B.cs:Doc.Size",
	}, []edgeSpec{"A.after -> A.java:Key.on", "A.lambda -> A.java:Key.on", "B.Run -> B.cs:Doc.Live"})
}

// TestViewTemplateIsNoPage: a component's template is bound by the pass that
// knows its component; a page's own script calls the page's functions.
func TestViewTemplateIsNoPage(t *testing.T) {
	got := checkEdges(t, map[string]string{
		"a.component.ts":   "import { Component } from '@angular/core';\n\n@Component({ selector: 'app-a', templateUrl: './a.component.html' })\nexport class AComponent {\n  save(): void {}\n}\n",
		"a.component.html": "<button (click)=\"save()\">Save</button>\n",
		"page.html":        "<button onclick=\"go()\">Go</button>\n<script>\nfunction go() { return 1; }\n</script>\n",
	}, []edgeSpec{"CALLS: (top level) -> a.component.ts:AComponent.save", "CALLS: (top level) -> page.html:go"}, nil)
	for _, e := range got {
		if strings.HasSuffix(e.Dst, "AComponent.save") && !strings.HasPrefix(e.Reason, "template of") {
			t.Errorf("%s -> %s was bound as a page's script: %s", e.Src, e.Dst, e.Reason)
		}
	}
}
