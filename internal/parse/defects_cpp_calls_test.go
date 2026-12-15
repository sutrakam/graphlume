package parse

import (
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
