package parse

import (
	"strings"
	"testing"
)

func TestCppDeclarationConstructs(t *testing.T) {
	res := parse(t, "a.cc", `void use(int n) {
  MutexLock l(mu);
  BenchmarkInstance instance(a, b);
  ValueUnion buff{n};
  ns::Thing t(3);
  Box<int> bx(4);
  std::string s("x");
  std::vector<int> v(3);
  int x(3);
  double d{1.0};
  Foo f(int);
  Foo h();
  Foo i;
  Foo k, m(2);
  const Foo cf(5);
  auto q(3);
  Foo bad(ns::x);
  TCHAR hostname[COUNT] = {0};
  Foo* ptr(make());
  Foo& ref(other);
}

Outer o(global_thing);
struct S { Member m(arg); };
`)
	var got []string
	for _, r := range res.References {
		if r.Kind == "reference.call.new" {
			got = append(got, r.Name+"@"+strings.TrimSpace(string(rune('0'+r.Range.Start.Line/10))+string(rune('0'+r.Range.Start.Line%10))))
		}
	}
	// Foo f(int); Foo h(); std types, built-in types, auto, and a declaration
	// outside a function body that may be a function (Outer o(global_thing);
	// Member m(arg);) are not constructions.
	wantList(t, "constructions", got, []string{
		"MutexLock@02", "BenchmarkInstance@03", "ValueUnion@04", "Thing@05", "Box@06", "Foo@14", "Foo@15",
	})
}

func TestCppTestMacrosAreNamedByTheirArguments(t *testing.T) {
	res := parse(t, "t.cc", `TEST(Suite, Name) { run(); }
TEST_F(ns::Fixture, Other) {}
TYPED_TEST(Typed, Works) {}
BENCHMARK_F(BM_Fixture, Bench)(benchmark::State& state) {}
REGISTER_THING(widget) { setup(); }
MY_MACRO(a, b) {}
int real(int x) { return x; }
class K { public: K() {} API() {} };
`)
	var names []string
	for _, s := range res.Symbols {
		names = append(names, s.Name)
	}
	wantList(t, "symbols", names, []string{
		"Suite.Name", "ns::Fixture.Other", "Typed.Works", "BM_Fixture.Bench", "real", "K", "K", "API",
	})
}

func TestCppDestructorsAndOperators(t *testing.T) {
	res := parse(t, "comp.cc", `class Comparator {
public:
  ~Comparator() {}
  bool operator==(const Comparator& other) const { return true; }
};

Comparator::~Comparator() {}
bool Comparator::operator==(const Comparator& other) const { return true; }
`)
	var got []string
	for _, s := range res.Symbols {
		got = append(got, string(s.Kind)+" "+s.Name)
	}
	wantList(t, "symbols", got, []string{
		"class Comparator",
		"method ~Comparator",
		"method operator==",
		"method ~Comparator",
		"method operator==",
	})
}

// An annotation macro after the parameter list of an operator
// (`operator=(T&& rhs) YAML_CPP_NOEXCEPT {`) is masked like the one after a
// named function's. Left in, the grammar lost the class and every class of the
// file after it: yaml-cpp's setting.h had none of its members qualified, and
// `m_intFmt.get()` found no `Setting.get`.
func TestCppTrailingMacroAfterOperator(t *testing.T) {
	res := parse(t, "setting.hpp", `namespace YAML {
template <typename T>
class Setting {
 public:
  Setting() : m_value() {}
  const T get() const { return m_value; }
 private:
  T m_value;
};

class SettingChanges {
 public:
  SettingChanges(SettingChanges&&) YAML_CPP_NOEXCEPT = default;
  SettingChanges& operator=(SettingChanges&& rhs) YAML_CPP_NOEXCEPT {
    if (this == &rhs)
      return *this;
    clear();
    return *this;
  }
  bool operator()(int x) const YAML_CPP_NOEXCEPT { return x > 0; }
  void clear() YAML_CPP_NOEXCEPT {}
};
}
`)
	var got []string
	for _, s := range res.Symbols {
		got = append(got, s.FQN)
	}
	wantList(t, "qualified names", got, []string{
		"", "",
		"setting.hpp:Setting.Setting", "setting.hpp:Setting.get",
		"",
		"setting.hpp:SettingChanges.operator=", "setting.hpp:SettingChanges.operator()", "setting.hpp:SettingChanges.clear",
	})
}

// A conversion operator, `operator bool() const`, is a definition, in its class
// and out of line, named `operator bool` like the operators the grammar names
// with an operator_name. It defined nothing: the calls in yaml-cpp's
// `Stream::operator bool() const` were the namespace's.
func TestCppConversionOperators(t *testing.T) {
	res := parse(t, "conv.cpp", `namespace YAML {
class S {
 public:
  explicit operator bool() const { return ok(); }
  operator const char*() const { return 0; }
  bool operator()(int x) const { return x > 0; }
  bool ok() const;
};
S::operator bool() const {
  return S::eof() != 0;
}
template <typename T>
Box<T>::operator T() const { return make(); }
}
`)
	var got []string
	for _, s := range res.Symbols {
		got = append(got, string(s.Kind)+" "+s.Name+" "+s.FQN)
	}
	wantList(t, "symbols", got, []string{
		"package YAML ",
		"class S ",
		"method operator bool conv.cpp:S.operator bool",
		"method operator const char* conv.cpp:S.operator const char*",
		"method operator() conv.cpp:S.operator()",
		"method operator bool conv.cpp:S.operator bool",
		"method operator T conv.cpp:Box.operator T",
	})
}

// A macro call written as a statement of its own, with no semicolon, in front
// of a namespace (googletest's `GTEST_DISABLE_MSC_WARNINGS_PUSH_(4251 ...)`, at
// the top of 32 of its headers) is masked: the grammar read it as the head of a
// declaration that swallowed the namespace, and the file defined nothing.
// gtest-message.h has a function declaration between the two.
func TestCppMacroStatementBeforeNamespace(t *testing.T) {
	res := parse(t, "gtest-assertion-result.hpp", `#include "gtest/internal/gtest-port.h"

GTEST_DISABLE_MSC_WARNINGS_PUSH_(4251                                   \
/* class A needs to have dll-interface to be used by clients of class B */)

void operator<<(const testing::internal::Secret&, int);

namespace testing {
class GTEST_API_ AssertionResult {
 public:
  const char* message() const { return "x"; }
  const char* failure_message() const { return message(); }
};
}  // namespace testing

GTEST_DISABLE_MSC_WARNINGS_POP_()  // 4251
`)
	var got []string
	for _, s := range res.Symbols {
		got = append(got, string(s.Kind)+" "+s.FQN)
	}
	wantList(t, "symbols", got, []string{
		"package ",
		"class ",
		"function gtest-assertion-result.hpp:AssertionResult.message",
		"function gtest-assertion-result.hpp:AssertionResult.failure_message",
	})
}

// An alias at namespace scope of a plain class name is that class (a supertype
// reference, as a base would be); one of a pointer, a built-in, or one written
// in a class or a template (where it names a template parameter as often as
// not) is not.
func TestCppAliasOfAClassIsItsSupertype(t *testing.T) {
	res := parse(t, "alias.cpp", `namespace YAML {
typedef HandlerTest GenEmitterTest;
using AliasTest = ns::HandlerTest;
typedef Foo* FooPtr;
typedef int Id;
template <typename T> using Vec = Vector<T>;
template <typename R>
class Holder {
  using Result = R;
  typedef R Other;
};
}
`)
	var got []string
	for _, r := range res.References {
		if r.Kind == "reference.extends" {
			got = append(got, r.Name)
		}
	}
	wantList(t, "supertypes", got, []string{"HandlerTest", "HandlerTest"})
}
