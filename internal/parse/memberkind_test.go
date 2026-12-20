package parse

import (
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// kindsOf lists a file's definitions as "kind name fqn-qualifier [singleton]",
// sorted, for comparing against what the member-kind rules say.
func kindsOf(t *testing.T, path, src string) []string {
	t.Helper()
	res := parse(t, path, src)
	var out []string
	for _, s := range res.Symbols {
		switch s.Kind {
		case model.KindFunction, model.KindMethod, model.KindClass, model.KindInterface:
		default:
			continue
		}
		qual := strings.TrimPrefix(s.FQN, path+":")
		if qual == "" {
			qual = s.Name
		}
		line := string(s.Kind) + " " + qual
		if s.Singleton {
			line += " singleton"
		}
		out = append(out, line)
	}
	sort.Strings(out)
	return out
}

func TestPythonMemberKinds(t *testing.T) {
	got := kindsOf(t, "a.py", `
def top(): pass

class C:
    def m(self):
        def inner(): pass
        return inner

    @staticmethod
    def s(): pass

    @classmethod
    def c(cls): pass

    @property
    def p(self): return 1

    class N:
        def nm(self): pass

def outer():
    class Local:
        def lm(self): pass
    def helper(): pass
    return Local, helper
`)
	wantList(t, "python kinds", got, []string{
		"class C",
		"class C.N",
		"class outer.<locals>.Local",
		"function C.m.<locals>.inner",
		"function outer",
		"function outer.<locals>.helper",
		"function top",
		"method C.N.nm",
		"method C.c",
		"method C.m",
		"method C.p",
		"method C.s",
		"method outer.<locals>.Local.lm",
	})
}

func TestRustMemberKinds(t *testing.T) {
	got := kindsOf(t, "a.rs", `
fn top() {}

struct S;

impl S {
    fn new() -> S { S }
    fn m(&self) {
        fn inner() {}
        inner();
    }
}

trait T {
    fn req(&self);
    fn provided(&self) {}
    fn assoc() -> Self where Self: Sized;
}

impl T for S {
    fn req(&self) {}
    fn assoc() -> Self { S }
}

mod inner_mod {
    pub fn free() {}
}
`)
	wantList(t, "rust kinds", got, []string{
		"class S",
		"function S.m.<locals>.inner",
		"function free",
		"function top",
		"interface T",
		"method S.assoc",
		"method S.m",
		"method S.new",
		"method S.req",
		"method T.assoc",
		"method T.provided",
		"method T.req",
	})
}

func TestKotlinMemberKinds(t *testing.T) {
	got := kindsOf(t, "a.kt", `package p

fun top() {}

fun String.ext() {}

class C {
    fun m() {
        fun local() {}
        local()
    }
    fun Int.memberExt() {}
    companion object {
        fun cm() {}
    }
}

object O {
    fun om() {}
}

interface I {
    fun im()
    fun dm() {}
}

enum class E {
    A, B;
    fun label() = name
}

class D {
    companion object Named {
        fun nm() {}
    }
}

data object Unit2
`)
	wantList(t, "kotlin kinds", got, []string{
		"class C",
		"class D",
		"class E",
		"class O singleton",
		"class Unit2 singleton",
		"function C.m.<locals>.local",
		"function ext",
		"function top",
		"interface I",
		"method C.cm",
		"method C.m",
		"method C.memberExt",
		"method D.nm",
		"method E.label",
		"method I.dm",
		"method I.im",
		"method O.om",
	})
}

func TestScalaMemberKinds(t *testing.T) {
	got := kindsOf(t, "b.scala", `package p

def top(): Int = 1

class C {
  def m(): Int = {
    def local(): Int = 1
    local()
  }
}

object C {
  def cm(): Int = 1
}

object O {
  def om(): Int = 1
}

case object CO

trait T {
  def tm(): Int
  def td(): Int = 1
}

object T {
  def make(): T = ???
}

case class P(x: Int)

object P {
  def zero: P = P(0)
}

extension (s: String)
  def ext: Int = 1
`)
	wantList(t, "scala kinds", got, []string{
		"class C",
		"class CO singleton",
		"class O singleton",
		"class P",
		"function ext",
		"function top",
		"interface T",
		"method C.cm",
		"method C.m",
		"method O.om",
		"method P.zero",
		"method T.make",
		"method T.td",
		"method T.tm",
	})
}

// A Scala object in another scope than the class of its name is no companion:
// it stays an object of its own.
func TestScalaObjectInOtherScopeIsNoCompanion(t *testing.T) {
	got := kindsOf(t, "c.scala", `package p

class W

object Outer {
  object W {
    def make(): Int = 1
  }
}
`)
	wantList(t, "scala scopes", got, []string{
		"class Outer singleton",
		"class Outer.W singleton",
		"class W",
		"method Outer.W.make",
	})
}

// TestObjectsKeepTheirDeclarationAsSignature: an object is a class by kind,
// flagged singleton, and its signature still reads `object`, so an outline or
// a symbol answer tells it from a class.
func TestObjectsKeepTheirDeclarationAsSignature(t *testing.T) {
	for path, want := range map[string]map[string]string{
		"a.kt":    {"O": "data object O", "Plain": "object Plain"},
		"b.scala": {"O": "object O extends App", "CO": "case object CO"},
	} {
		src := map[string]string{
			"a.kt":    "package p\n\ndata object O {\n    fun om() {}\n}\n\nobject Plain\n",
			"b.scala": "object O extends App {\n  def om(): Int = 1\n}\ncase object CO\n",
		}[path]
		got := map[string]string{}
		for _, s := range parse(t, path, src).Symbols {
			if s.Kind == model.KindClass {
				if !s.Singleton {
					t.Errorf("%s: %s is not flagged singleton", path, s.Name)
				}
				got[s.Name] = s.Signature
			}
		}
		for name, sig := range want {
			if got[name] != sig {
				t.Errorf("%s: %s signature %q, want %q", path, name, got[name], sig)
			}
		}
	}
}
