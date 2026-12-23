package pipeline

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestCPPResolution indexes a small C++ project (headers in include/ with the
// `.cpp` that defines them, an `.inl` of templates, a namesake under third_party/,
// and five translation units) and checks every call against what `#include` makes
// it reach.
//
// What it is built to catch: `total_area` and `clamp`, which third_party/other.cpp
// defines too and which only the file that includes the header means (an include
// of shape.hpp covers shape.cpp, which is how the pair is told); an `.hh`
// header, and an `.inl`, which pair with their sources by their stem; a function
// in an anonymous namespace (`helper`) of shape.cpp that stats.cpp, which does not
// include it, also calls by name, and which no other file can link to; and the
// standard library (`std::sort`, `std::cout`), which is the system's and not the
// repository's.
//
// What it does not bind, by design: a method of a class that third_party/other.cpp
// also defines (`st.push(3)`, where both `Stack`s have a `push`), because the
// two definitions are in different files and nothing in the call chooses between
// them; a function reached through a header that an included header includes
// (only the file's own includes are read); and a neighbour's function that no
// include of the file names, which binds at low and is listed as known.
func TestCPPResolution(t *testing.T) {
	got := langEdges(t, cppFixture())
	high, med := model.ConfidenceHigh, model.ConfidenceMedium
	wants := []want{
		{"src/main.cpp:main", "src/main.cpp:local_sum", high},
		{"src/main.cpp:main", "src/shape.cpp:total_area", high},
		{"src/main.cpp:main", "src/format.cpp:describe", high},
		{"src/main.cpp:main", "src/stack.cpp:peek_or", high},
		{"src/main.cpp:main", "src/main.cpp:fill", high},
		{"src/main.cpp:main", "src/stack.cpp:Stack.size", med},
		// A method declared in the header and defined in the .cpp: the header's
		// declaration is no symbol of its own, so the definition is the one reached.
		{"src/main.cpp:main", "src/shape.cpp:Shape.area", med},
		{"src/main.cpp:main", "include/shape.hpp:Shape", med},
		{"src/shape.cpp:total_area", "src/shape.cpp:helper", high},
		{"src/shape.cpp:total_area", "src/shape.cpp:clamp", high},
		{"src/shape.cpp:Shape.area", "src/shape.cpp:clamp", high},
		{"src/stack.cpp:Stack.push", "src/shape.cpp:clamp", high},
		{"src/stack.cpp:Stack.empty", "src/stack.cpp:Stack.size", high},
		{"src/stack.cpp:Stack.pop", "src/stack.cpp:Stack.empty", high},
		{"src/stack.cpp:peek_or", "src/stack.cpp:Stack.empty", med},
		{"src/stack.cpp:peek_or", "src/stack.cpp:Stack.size", med},
		{"src/render.cpp:render", "src/shape.cpp:clamp", high},
		{"src/render.cpp:render", "include/math.inl:square", high},
		{"src/render.cpp:render_twice", "src/render.cpp:render", high},
		{"third_party/other.cpp:total_area", "third_party/other.cpp:clamp", high},
		{"third_party/other.cpp:Stack.push", "third_party/other.cpp:clamp", high},
	}
	forbid := []want{
		{Src: "src/main.cpp:main", Dst: "third_party/other.cpp:total_area"},
		{Src: "src/main.cpp:main", Dst: "third_party/other.cpp:Stack"},
		{Src: "src/render.cpp:render", Dst: "third_party/other.cpp:clamp"},
		{Src: "src/stack.cpp:Stack.push", Dst: "third_party/other.cpp:clamp"},
		{Src: "third_party/other.cpp:total_area", Dst: "src/shape.cpp:clamp"},
	}
	// A function of an anonymous namespace in a neighbour that the file does not
	// include has internal linkage: nothing outside shape.cpp can name it, and
	// the same-directory tier used to bind it, wrongly and at low.
	forbid = append(forbid, want{Src: "src/stats.cpp:variance", Dst: "src/shape.cpp:helper"})
	scoreEdges(t, got, wants, forbid, nil)
}

// TestCPPQualifiedCallsAndSplitMembers covers what a C++ library's layout does:
// a class declared in include/ and its members defined in src/, a call through
// a namespace (`geo::helper(2)`, `geo::util::twice(3)`), a call through a
// class (`Point::origin()`), `new Circle(1.0)`, and a mock expectation that
// names a method without calling it.
func TestCPPQualifiedCallsAndSplitMembers(t *testing.T) {
	got := langEdges(t, map[string]string{
		"include/shape.h": `#pragma once
namespace geo {
class Point {
 public:
  Point(int x, int y);
  int x() const;
  static Point origin();
};
class Shape {
 public:
  virtual ~Shape() {}
  void describe() const;
  Point center() const;
};
class Circle : public Shape {
 public:
  Circle(double r) : r_(r) {}
  void grow();
 private:
  double r_;
};
void helper(int n);
namespace util { int twice(int v); }
}
`,
		"src/shape.cpp": `#include "shape.h"
namespace geo {
Point::Point(int x, int y) {}
int Point::x() const { return 1; }
Point Point::origin() { return Point(0, 0); }
void Circle::grow() {}
void Shape::describe() const { helper(1); }
Point Shape::center() const { return Point::origin(); }
void helper(int n) { util::twice(n); }
namespace util { int twice(int v) { return v * 2; } }
}
`,
		"src/main.cpp": `#include "shape.h"
using namespace geo;
int run(Shape& s, Circle* c) {
  Point p = Point::origin();
  s.describe();
  c->grow();
  geo::helper(2);
  auto* h = new Circle(1.0);
  return p.x() + geo::util::twice(3);
}
`,
		"test/mock_test.cpp": `#include "shape.h"
void expectations() {
  EXPECT_CALL(handler, twice(_));
}
`,
	})
	high := model.ConfidenceHigh
	wants := []want{
		{"src/main.cpp:run", "src/shape.cpp:Point.origin", high},
		{"src/main.cpp:run", "src/shape.cpp:Shape.describe", high},
		{"src/main.cpp:run", "src/shape.cpp:Circle.grow", high},
		{"src/main.cpp:run", "src/shape.cpp:helper", high},
		{"src/main.cpp:run", "src/shape.cpp:twice", high},
		{"src/main.cpp:run", "src/shape.cpp:Point.x", high},
		{"src/main.cpp:run", "include/shape.h:Circle", high},
		{"src/shape.cpp:Shape.center", "src/shape.cpp:Point.origin", high},
		{"src/shape.cpp:helper", "src/shape.cpp:twice", high},
		{"src/shape.cpp:Shape.describe", "src/shape.cpp:helper", high},
	}
	forbid := []want{{Src: "test/mock_test.cpp:expectations", Dst: "src/shape.cpp:twice"}}
	// Also true, and not what this test is about.
	extra := []want{
		{Src: "include/shape.h:Circle", Dst: "include/shape.h:Shape"},
		{Src: "src/shape.cpp:Point.origin", Dst: "src/shape.cpp:Point.Point"},
	}
	scoreEdges(t, got, wants, forbid, extra)
}

func cppFixture() map[string]string {
	return map[string]string{
		"include/shape.hpp": `#pragma once
#include <vector>

class Shape {
 public:
  explicit Shape(double side);
  double area() const;

 private:
  double side_;
};

double clamp(double v, double lo, double hi);
double total_area(const std::vector<double>& sides);
`,
		"include/stack.hpp": `#pragma once
#include <vector>

class Stack {
 public:
  void push(int v);
  int pop();
  int size() const;
  bool empty() const;

 private:
  std::vector<int> items_;
};

int peek_or(const Stack& s, int fallback);
`,
		"src/stack.cpp": `#include "stack.hpp"
#include "shape.hpp"

void Stack::push(int v) { items_.push_back(static_cast<int>(clamp(v, 0.0, 1e6))); }

int Stack::size() const { return static_cast<int>(items_.size()); }

bool Stack::empty() const { return size() == 0; }

int Stack::pop() {
  if (empty()) return 0;
  int v = items_.back();
  items_.pop_back();
  return v;
}

int peek_or(const Stack& s, int fallback) { return s.empty() ? fallback : s.size(); }
`,
		"include/format.hh": `#pragma once
#include <string>

std::string describe(double v);
`,
		"include/math.inl": `#pragma once

template <typename T>
inline T square(T v) { return v * v; }
`,
		"src/shape.cpp": `#include "shape.hpp"
#include <algorithm>

namespace {
double helper(double v) { return v + 1.0; }
}

Shape::Shape(double side) : side_(side) {}

double Shape::area() const { return clamp(side_ * side_, 0.0, 100.0); }

double clamp(double v, double lo, double hi) { return std::min(std::max(v, lo), hi); }

double total_area(const std::vector<double>& sides) {
  double s = 0;
  for (double v : sides) s += clamp(helper(v), 0.0, 100.0);
  return s;
}
`,
		"src/format.cpp": `#include "format.hh"

std::string describe(double v) { return std::to_string(v); }
`,
		"third_party/other.hpp": `double clamp(double v, double lo, double hi);
double total_area(const double* sides, int n);
`,
		"third_party/other.cpp": `#include "other.hpp"

class Stack {
 public:
  void push(int v);
  int pop();
};

void Stack::push(int v) { clamp(v, 0, 9); }

int Stack::pop() { return 0; }

double clamp(double v, double lo, double hi) { return v; }

double total_area(const double* sides, int n) { return clamp(sides[0] * n, 0, 9); }
`,
		"src/main.cpp": `#include <iostream>
#include <vector>
#include "shape.hpp"
#include "format.hh"
#include "stack.hpp"

static double local_sum(const std::vector<double>& v) {
  double s = 0;
  for (double x : v) s += x;
  return s;
}

static int fill(Stack& st) {
  st.push(3);
  st.push(4);
  return st.pop();
}

int main() {
  std::vector<double> v{1, 2, 3};
  std::sort(v.begin(), v.end());
  Shape sh(2.0);
  v.push_back(sh.area());
  Stack st;
  int top = fill(st);
  std::cout << st.size() << peek_or(st, top);
  std::cout << describe(total_area(v)) << local_sum(v) << std::endl;
  return 0;
}
`,
		"src/render.cpp": `#include "shape.hpp"
#include "math.inl"

double render(double v) { return clamp(square(v), 0.0, 1.0); }

double render_twice(double v) { return render(render(v)); }
`,
		"src/stats.cpp": `double variance(double n) { return helper(n); }
double helper_only_here(double x) { return x; }
`,
	}
}

// TestCPPTypedefFixture covers a googletest fixture written as an alias of
// another: `typedef HandlerTest GenEmitterTest;` then `TEST_F(GenEmitterTest,
// x) { Parse(...); }`. The test is a member of the alias, and what the alias
// names declares Parse (yaml-cpp's gen_emitter_test.cpp, 499 tests, and
// handler_spec_test.cpp).
func TestCPPTypedefFixture(t *testing.T) {
	got := langEdges(t, map[string]string{
		"test/handler_test.h": `#pragma once
#include <string>
namespace YAML {
class HandlerTest : public ::testing::Test {
 protected:
  void Parse(const std::string& example) { run(example); }
  void run(const std::string& s) {}
};
}
`,
		"test/gen_emitter_test.cpp": `#include "handler_test.h"
namespace YAML {
namespace {
typedef HandlerTest GenEmitterTest;
using AliasTest = HandlerTest;
TEST_F(GenEmitterTest, first) {
  Parse("a");
}
TEST_F(AliasTest, second) {
  Parse("b");
}
}
}
`,
	})
	high := model.ConfidenceHigh
	wants := []want{
		{"test/gen_emitter_test.cpp:GenEmitterTest.first", "test/handler_test.h:HandlerTest.Parse", high},
		{"test/gen_emitter_test.cpp:AliasTest.second", "test/handler_test.h:HandlerTest.Parse", high},
	}
	extra := []want{
		{Src: "test/handler_test.h:HandlerTest.Parse", Dst: "test/handler_test.h:HandlerTest.run"},
		{Src: "test/gen_emitter_test.cpp:GenEmitterTest", Dst: "test/handler_test.h:HandlerTest"},
		{Src: "test/gen_emitter_test.cpp:AliasTest", Dst: "test/handler_test.h:HandlerTest"},
	}
	scoreEdges(t, got, wants, nil, extra)
}

// TestCPPFreeFunctionByArgumentCount covers a bare call whose name several
// files define, none of them included by the caller: yaml-cpp's tests call
// `Comment("c")`, which is YAML::Comment(const std::string&) in emittermanip.h
// and also YAML::Exp::Comment(), taking nothing, in exp.cpp; and `Decode(text)`
// stands for an overload set in one file. The functions the argument count
// leaves are all in one file, and that file is the one meant; it is a choice,
// so `low`. yaml-cpp's own `Load(text)` has that shape too, and is not bound:
// `load` is a name too generic for a last-resort rule (genericNames).
func TestCPPFreeFunctionByArgumentCount(t *testing.T) {
	got := langEdges(t, map[string]string{
		"include/yaml.h": `#pragma once
#include "node/parse.h"
#include "emittermanip.h"
`,
		"include/node/parse.h": `#pragma once
namespace YAML {
Node Load(const std::string& input);
Node Load(const char* input);
Node Decode(const std::string& input);
Node Decode(const char* input);
}
`,
		"src/parse.cpp": `#include "node/parse.h"
namespace YAML {
Node Load(const std::string& input) { return Load(input.c_str()); }
Node Load(const char* input) { return Node(); }
Node Decode(const std::string& input) { return Decode(input.c_str()); }
Node Decode(const char* input) { return Node(); }
}
`,
		"include/emittermanip.h": `#pragma once
namespace YAML {
inline _Comment Comment(const std::string& content) { return _Comment(content); }
}
`,
		"src/exp.h": `#pragma once
namespace YAML {
namespace Exp {
const RegEx& Comment();
const RegEx& Space();
}
}
`,
		"src/exp.cpp": `#include "exp.h"
namespace YAML {
namespace Exp {
const RegEx& Comment() { return Matcher(); }
const RegEx& Space() { return Matcher(); }
}
}
`,
		"src/other/space.cpp": `namespace Geo {
int Space(int a, int b) { return a + b; }
}
`,
		"test/node_test.cpp": `#include "yaml.h"
namespace YAML {
namespace {
void check() {
  Node doc = Load("a: b");
  Node two = Decode("a: b");
  out << Comment("comment");
  int n = Space(1);
}
}
}
`,
	})
	low := model.ConfidenceLow
	wants := []want{
		{"test/node_test.cpp:check", "src/parse.cpp:Decode", low},
		{"test/node_test.cpp:check", "include/emittermanip.h:Comment", low},
	}
	forbid := []want{
		{Src: "test/node_test.cpp:check", Dst: "src/exp.cpp:Comment"},
		// Neither Space takes one argument: the call is to something else.
		{Src: "test/node_test.cpp:check", Dst: "src/exp.cpp:Space"},
		{Src: "test/node_test.cpp:check", Dst: "src/other/space.cpp:Space"},
	}
	extra := []want{
		{Src: "src/parse.cpp:Load", Dst: "src/parse.cpp:Load"},
		{Src: "src/parse.cpp:Decode", Dst: "src/parse.cpp:Decode"},
		{Src: "src/exp.cpp:Comment", Dst: "src/exp.cpp:Matcher"},
		{Src: "src/exp.cpp:Space", Dst: "src/exp.cpp:Matcher"},
	}
	scoreEdges(t, got, wants, forbid, extra)
}

// TestCPPNestedNamespaceDefinition covers C++17's nested namespace definition,
// `namespace gfx::priv { ... }`, which declares priv inside sf in one line. A
// call `priv::ensureInit()` or `gfx::priv::ensureInit()` reaches the function a
// file declaring gfx::priv defines, and not a namesake with internal linkage (an
// anonymous namespace) in another file that also declares gfx::priv.
func TestCPPNestedNamespaceDefinition(t *testing.T) {
	got := langEdges(t, map[string]string{
		"src/GLExtensions.hpp": `#pragma once
namespace gfx::priv {
void ensureInit();
}
`,
		"src/GLExtensions.cpp": `#include "GLExtensions.hpp"
namespace gfx::priv {
void ensureInit() { }
}
`,
		"src/GlxContext.cpp": `namespace {
void ensureInit(int display) { }
}
namespace gfx::priv {
void GlxContext::make() { ensureInit(1); }
}
`,
		"src/WglContext.cpp": `namespace {
void ensureInit(int display) { }
}
namespace gfx::priv {
void WglContext::make() { ensureInit(2); }
}
`,
		"src/VertexBuffer.cpp": `#include "GLExtensions.hpp"
namespace gfx {
void VertexBuffer::update() { priv::ensureInit(); }
void VertexBuffer::bind() { gfx::priv::ensureInit(); }
}
`,
	})
	high := model.ConfidenceHigh
	wants := []want{
		{"src/VertexBuffer.cpp:VertexBuffer.update", "src/GLExtensions.cpp:ensureInit", high},
		{"src/VertexBuffer.cpp:VertexBuffer.bind", "src/GLExtensions.cpp:ensureInit", high},
	}
	forbid := []want{
		{Src: "src/VertexBuffer.cpp:VertexBuffer.update", Dst: "src/GlxContext.cpp:ensureInit"},
		{Src: "src/VertexBuffer.cpp:VertexBuffer.update", Dst: "src/WglContext.cpp:ensureInit"},
	}
	// Also true: each context calls its own file's helper.
	extra := []want{
		{Src: "src/GlxContext.cpp:GlxContext.make", Dst: "src/GlxContext.cpp:ensureInit"},
		{Src: "src/WglContext.cpp:WglContext.make", Dst: "src/WglContext.cpp:ensureInit"},
	}
	scoreEdges(t, got, wants, forbid, extra)
}

// TestCPPBlockUsingDeclaration covers `using a::b::f;` in a function body or
// a test case: the bare f() after it is a::b::f, defined in a header that the
// caller reaches only through another header, and a namesake elsewhere is not
// it.
func TestCPPBlockUsingDeclaration(t *testing.T) {
	got := langEdges(t, map[string]string{
		"include/lib/os.h": `#pragma once
namespace lib {
namespace details {
namespace os {
bool create_dir(const char* path);
}
}
}
#include "os-inl.h"
`,
		"include/lib/os-inl.h": `#pragma once
namespace lib {
namespace details {
namespace os {
inline bool create_dir(const char* path) { return true; }
}
}
}
`,
		"tools/other.cpp": `namespace tools {
bool create_dir(const char* path) { return false; }
}
`,
		"tests/includes.h": `#pragma once
#include "lib/os.h"
`,
		"tests/test_misc.cpp": `#include "includes.h"
void check_dirs() {
  using lib::details::os::create_dir;
  bool ok = create_dir("logs");
}
`,
	})
	wants := []want{
		{"tests/test_misc.cpp:check_dirs", "include/lib/os-inl.h:create_dir", model.ConfidenceHigh},
	}
	forbid := []want{{Src: "tests/test_misc.cpp:check_dirs", Dst: "tools/other.cpp:create_dir"}}
	scoreEdges(t, got, wants, forbid, nil)
}

// TestCPPNamedCastReceiver covers a call made on a named cast,
// `static_cast<iterator_buffer&>(buf).flush()`: the cast states the type, and
// the call is that class's flush, not the namesake of an unrelated class.
func TestCPPNamedCastReceiver(t *testing.T) {
	got := langEdges(t, map[string]string{
		"include/base.h": `#pragma once
template <typename T> class buffer {
 public:
  void clear() {}
};
template <typename OutputIt, typename T>
class iterator_buffer : public buffer<T> {
 public:
  static void grow(buffer<T>& buf, int n) {
    static_cast<iterator_buffer&>(buf).flush();
  }
  void flush() { this->clear(); }
};
`,
		"src/file.cpp": `class file {
 public:
  void flush() {}
};
void sync(file& f) { f.flush(); }
`,
	})
	wants := []want{
		{"include/base.h:iterator_buffer.grow", "include/base.h:iterator_buffer.flush", model.ConfidenceHigh},
	}
	forbid := []want{{Src: "include/base.h:iterator_buffer.grow", Dst: "src/file.cpp:file.flush"}}
	extra := []want{
		{Src: "include/base.h:iterator_buffer.flush", Dst: "include/base.h:buffer.clear"},
		{Src: "src/file.cpp:sync", Dst: "src/file.cpp:file.flush"},
		{Src: "include/base.h:iterator_buffer", Dst: "include/base.h:buffer"},
	}
	scoreEdges(t, got, wants, forbid, extra)
}

// TestCPPLowerCaseNameIsUniqueToo covers the last-resort rules for a bare call
// that nothing the file includes settles: the one function of that name in the
// repository, or the one file whose overloads take the argument count. C++ has
// no export rule written in the case of a name, so a lower-case function
// (logkit's `throw_log_ex`, `getDataSize`) is as reachable as a
// capitalised one (yaml-cpp's `Load`); only internal linkage (`static`, an
// anonymous namespace) keeps a function in its own file.
func TestCPPLowerCaseNameIsUniqueToo(t *testing.T) {
	got := langEdges(t, map[string]string{
		"include/logkit/common.h": `#pragma once
namespace logkit {
void throw_log_ex(const std::string &msg, int last_errno);
void throw_log_ex(std::string msg);
void fwrite_bytes(const void *ptr, size_t n, FILE *fp);
}
#include "common-inl.h"
`,
		"include/logkit/common-inl.h": `#pragma once
namespace logkit {
inline void throw_log_ex(const std::string &msg, int last_errno) { raise(msg); }
inline void throw_log_ex(std::string msg) { raise(msg); }
inline void fwrite_bytes(const void *ptr, size_t n, FILE *fp) { }
}
`,
		"include/logkit/details/os.h": `#pragma once
#include <logkit/common.h>
`,
		"src/hidden.cpp": `static void secret_helper(int n) { }
namespace { void other_helper(int n) { } }
`,
		"include/logkit/sinks/stdout_sinks-inl.h": `#pragma once
#include <logkit/details/os.h>
namespace logkit {
namespace sinks {
inline void log_it(int handle) {
    if (handle == -1) {
        throw_log_ex("failed", errno);
    }
    fwrite_bytes(0, 1, 0);
    secret_helper(1);
    other_helper(2);
}
}
}
`,
		// A free pushEvent in one backend, and a member pushEvent of the base
		// class another backend's methods inherit: in a member function the
		// bare name is not the free function by uniqueness.
		"src/DRM/InputImpl.cpp": `namespace gfx::priv::InputImpl {
void pushEvent(const Event& event) { }
}
`,
		"src/WindowImpl.cpp": `namespace gfx::priv {
void WindowImpl::pushEvent(const Event& event) { }
}
`,
		"src/Win32/WindowImplWin32.cpp": `namespace gfx::priv {
void WindowImplWin32::processEvent(int message) { pushEvent(message); }
}
`,
		// An Objective-C++ backend's function is not reached by uniqueness from
		// a C++ file of another backend.
		"src/iOS/WindowImplUIKit.mm": `void WindowImplUIKit::forwardEvent(Event event) { }
`,
		"src/Android/WindowImplAndroid.cpp": `int WindowImplAndroid::processKey(int key) { forwardEvent(key); return 1; }
`,
	})
	low := model.ConfidenceLow
	wants := []want{
		{"include/logkit/sinks/stdout_sinks-inl.h:log_it", "include/logkit/common-inl.h:throw_log_ex", low},
		{"include/logkit/sinks/stdout_sinks-inl.h:log_it", "include/logkit/common-inl.h:fwrite_bytes", low},
	}
	forbid := []want{
		{Src: "include/logkit/sinks/stdout_sinks-inl.h:log_it", Dst: "src/hidden.cpp:secret_helper"},
		{Src: "include/logkit/sinks/stdout_sinks-inl.h:log_it", Dst: "src/hidden.cpp:other_helper"},
		{Src: "src/Win32/WindowImplWin32.cpp:WindowImplWin32.processEvent", Dst: "src/DRM/InputImpl.cpp:pushEvent"},
		{Src: "src/Android/WindowImplAndroid.cpp:WindowImplAndroid.processKey", Dst: "src/iOS/WindowImplUIKit.mm:forwardEvent"},
	}
	extra := []want{{Src: "src/Win32/WindowImplWin32.cpp:WindowImplWin32.processEvent", Dst: "src/WindowImpl.cpp:WindowImpl.pushEvent"}}
	scoreEdges(t, got, wants, forbid, extra)
}
