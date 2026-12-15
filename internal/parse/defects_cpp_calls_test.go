package parse

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

func TestCppQualifiedAndAllocatingCallsAreRecorded(t *testing.T) {
	res := parse(t, "a.cc", `void use() {
  Point::origin();
  geo::helper(1);
  geo::util::twice(2);
  ns::make<int>(3);
  auto* c = new Circle(1.0);
  auto* d = new geo::Disc(2);
  auto* e = new Box<int>(3);
  p.scaled<int>(4);
  plain(5);
}
`)
	var got []string
	for _, r := range res.References {
		if strings.HasPrefix(r.Kind, "reference.call") {
			got = append(got, r.Kind+" "+r.Name+"/"+r.Receiver+"/"+string(r.ReceiverKind))
		}
	}
	wantList(t, "calls", got, []string{
		"reference.call origin/Point/scope",
		"reference.call helper/geo/scope",
		"reference.call twice/geo::util/scope",
		"reference.call make/ns/scope",
		"reference.call.new Circle//bare",
		"reference.call.new Disc/geo/scope",
		"reference.call.new Box//bare",
		"reference.call scaled/p/name",
		"reference.call plain//bare",
	})
}

func TestCppMockExpectationIsNotACall(t *testing.T) {
	res := parse(t, "a_test.cc", `TEST(Suite, Name) {
  EXPECT_CALL(handler, OnScalar(_, "?", 0, Eq(x)));
  ON_CALL(*mock, Get(1)).WillByDefault(Return(3));
  real_call(handler);
}
`)
	wantList(t, "calls", refNames(res, "reference.call"), []string{
		"EXPECT_CALL/", "Eq/", "ON_CALL/", "Return/", "WillByDefault/?", "real_call/",
	})
}

func TestCppInternalLinkageIsPrivate(t *testing.T) {
	res := parse(t, "a.cc", `static int helper() { return 1; }
int shared() { return 2; }
namespace {
int hidden() { return 3; }
class Local { public: void run() {} };
}
namespace lib {
int visible() { return 4; }
static int limited() { return 5; }
}
class Widget { public: static void make() {} void use() {} };
`)
	private := map[string]bool{}
	for _, s := range res.Symbols {
		private[s.Name] = s.Private
	}
	for name, want := range map[string]bool{
		"helper": true, "shared": false, "hidden": true, "Local": true, "run": true,
		"visible": false, "limited": true, "Widget": false, "make": false, "use": false,
	} {
		if got, ok := private[name]; !ok || got != want {
			t.Errorf("%s: private %v (present %v), want %v", name, got, ok, want)
		}
	}
}

func TestCppAnnotationBeforeOverrideDoesNotCostTheClass(t *testing.T) {
	res := parse(t, "a.hpp", `class API Failure : public Base {
 public:
  Failure(const Failure&) = default;
  ~Failure() NOEXCEPT_MACRO override;
  void what() FOO_ANNOTATION const final;
};
class Next { public: void go() {} };
`)
	var names []string
	for _, s := range res.Symbols {
		if s.Kind == model.KindClass {
			names = append(names, s.Name)
		}
	}
	wantList(t, "classes", names, []string{"Failure", "Next"})
}

// A nested namespace definition, `namespace gfx::priv { }`, declares priv (inside
// sf), and is recorded under that innermost name: a call is written `priv::f()`
// and the resolver looks the namespace up by the qualifier's last segment.
func TestCppNestedNamespaceIsNamedByItsInnermostSegment(t *testing.T) {
	res := parse(t, "a.cpp", `namespace gfx::priv {
void f() {}
}
namespace a::inline b::c {
void g() {}
}
namespace plain {
void h() {}
}
`)
	var got []string
	for _, s := range res.Symbols {
		if s.Kind == model.KindPackage {
			got = append(got, s.Name)
		}
	}
	wantList(t, "namespaces", got, []string{"priv", "c", "plain"})
}

// A using-declaration in a block, `using logkit::details::make_unique;`, makes
// the bare name stand for that namespace's function for the rest of the block:
// the call is recorded as if written `logkit::details::make_unique(...)`. A
// call of the same name before it, or outside the block, is not touched, and
// neither is `using namespace`, an alias, or a name the declaration does not
// introduce.
func TestCppBlockUsingDeclarationQualifiesTheBareCall(t *testing.T) {
	res := parse(t, "a.cpp", `void before() { make_unique(0); }
void run() {
  make_unique(1);
  using logkit::details::make_unique;
  using namespace other;
  using Alias = ns::Thing;
  auto f = make_unique(2);
  if (f) { make_unique(3); }
  create_dir(4);
}
void after() { make_unique(5); }
`)
	var got []string
	for _, r := range res.References {
		if r.Kind == "reference.call" {
			got = append(got, fmt.Sprintf("%d %s/%s/%s", r.Range.Start.Line, r.Name, r.Receiver, r.ReceiverKind))
		}
	}
	wantList(t, "calls", got, []string{
		"1 make_unique//bare",
		"3 make_unique//bare",
		"7 make_unique/logkit::details/scope",
		"8 make_unique/logkit::details/scope",
		"9 create_dir//bare",
		"11 make_unique//bare",
	})
}

// A named cast states the type of the value it yields: a call made on
// `static_cast<iterator_buffer&>(buf)` is made on an iterator_buffer, and one
// on `dynamic_cast<const geo::Disc*>(s)` on a geo::Disc. The written type is
// the receiver; qualifiers, `&` and `*` are not part of it. A cast to a
// template parameter or a built-in type is still recorded (the resolver finds
// no such class), and a C-style cast is not read.
func TestCppNamedCastStatesTheReceiverType(t *testing.T) {
	res := parse(t, "a.cpp", `void grow(buffer<T>& buf) {
  static_cast<iterator_buffer&>(buf).flush();
  dynamic_cast<const geo::Disc*>(s)->area();
  reinterpret_cast<Box<int>*>(p)->open();
  ((Plain*)q)->run();
}
`)
	var got []string
	for _, r := range res.References {
		if r.Kind == "reference.call" && r.Name != "static_cast" && r.Name != "dynamic_cast" && r.Name != "reinterpret_cast" {
			got = append(got, r.Name+"/"+r.Receiver+"/"+r.ReceiverKind)
		}
	}
	wantList(t, "calls", got, []string{
		"flush/iterator_buffer/type",
		"area/geo::Disc/type",
		"open/Box/type",
		"run/?/expr",
	})
}

// A bare call of a name the enclosing function binds - a local lambda or
// function object, a parameter - calls that value, not a function of the same
// name elsewhere: a socket module declares `static const auto
// getErrorString = [](DWORD e) {...}` and calls it, beside a free
// getErrorString in another module. It is recorded as an indirect call. A
// call in another function is left alone.
func TestCppCallOfALocalValueIsIndirect(t *testing.T) {
	res := parse(t, "a.cpp", `void load() {
  int n = 0;
  static const auto getErrorString = [](int e) -> std::string { return ""; };
  if (bad) { log(getErrorString(1)); }
}
void apply(const std::function<void()>& callback, int n) { callback(); helper(n); }
void other() { getErrorString(2); callback(); }
`)
	var got []string
	for _, r := range res.References {
		if strings.HasPrefix(r.Kind, "reference.call") && (r.Name == "getErrorString" || r.Name == "callback" || r.Name == "helper") {
			got = append(got, fmt.Sprintf("%d %s %s", r.Range.Start.Line, r.Name, strings.TrimPrefix(r.Kind, "reference.call")))
		}
	}
	wantList(t, "calls", got, []string{
		"4 getErrorString " + IndirectCallSuffix,
		"6 callback " + IndirectCallSuffix,
		"6 helper ",
		"7 getErrorString ",
		"7 callback ",
	})
}
