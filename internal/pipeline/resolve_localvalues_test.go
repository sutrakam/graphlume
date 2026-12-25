package pipeline

import "testing"

// TestLocalNameIsNotTheFunction: a parameter, a local variable or a loop
// variable that has a function's name is what a call of that name calls, and
// the function is not. Each file also calls the function where nothing hides
// it, which stays bound.
func TestLocalNameIsNotTheFunction(t *testing.T) {
	runScopeCases(t, []scopeCase{
		{
			name: "d", in: "a.d",
			files: map[string]string{"a.d": `module a;
int f(int x) { return x; }
int g(int x) { return x; }
int param(int function(int) f) { return f(1) + g(1); }
int local() { auto f = (int x) => x; return f(1) + g(1); }
int each() { foreach (f; list) { f(1); } return f(2); }
int loop() { for (int g = 0; g < 2; g++) { g(1); } return g(2); }
int literal() { auto z = (f) => f(1); return f(2); }
int caught() { try { f(1); } catch (Exception g) { g(1); } return 0; }
class C { int q() { int f = 1; return f(2) + g(2); } }
version (Posix) { int early() { return f(1); } }
`},
			want: []string{
				"param > a.d:g", "local > a.d:g", "each > a.d:f", "loop > a.d:g", "literal > a.d:f",
				"caught > a.d:f", "C.q > a.d:g", "early > a.d:f",
			},
		},
		{
			name: "fortran", in: "a.f90",
			files: map[string]string{"a.f90": `module m
contains
  function square(x) result(r)
    real :: x, r
    r = x * x
  end function
  subroutine array()
    real :: square(10), d
    d = square(3)
  end subroutine
  subroutine dimensioned()
    real, dimension(5) :: SQUARE
    d = square(2)
  end subroutine
  subroutine dummy(square)
    real, external :: square
    real :: d
    d = square(3.0)
  end subroutine
  subroutine plain()
    real :: d
    d = Square(3.0)
  end subroutine
  subroutine typed()
    real, external :: linked
    real :: d
    d = linked(3.0)
  end subroutine
end module
real function linked(x)
  linked = x
end function
`},
			want: []string{"m.plain > a.f90:m.square", "m.typed > a.f90:linked"},
		},
		{
			name: "cuda", in: "a.cu",
			files: map[string]string{"a.cu": `__device__ int f(int x) { return x; }
int g(int x) { return x; }
__global__ void pointer(int (*f)(int)) { f(1); g(1); }
void local() { auto f = [](int x) { return x; }; f(1); { auto g = f; g(1); } g(2); }
`},
			want: []string{"pointer > a.cu:g", "local > a.cu:g"},
		},
		{
			name: "starlark", in: "a.bzl",
			files: map[string]string{"a.bzl": `def f(x):
    return x

def g(x):
    return x

def param(f):
    return f(1) + g(1)

def local():
    f = lambda x: x
    for g in [1]:
        g(1)
    return f(1)

def plain():
    return [f(1) for f in [1]] + [g(1)]
`},
			want: []string{"param > a.bzl:g", "plain > a.bzl:g"},
		},
		{
			name: "squirrel", in: "a.nut",
			files: map[string]string{"a.nut": `function f(x) { return x; }
function g(x) { return x; }
function param(f, k = 2) { return f(1) + g(1); }
function local1() {
  local f = function(x) { return x; };
  foreach (i, g in arr) { g(1); }
  return f(1) + g(2);
}
function caught() { try { f(1); } catch (g) { g(1); } }
`},
			want: []string{"param > a.nut:g", "local1 > a.nut:g", "caught > a.nut:f"},
		},
		{
			name: "cairo", in: "a.cairo",
			files: map[string]string{"a.cairo": `fn f(x: felt252) -> felt252 { x }
fn g(x: felt252) -> felt252 { x }
fn param(f: felt252) -> felt252 { f(1) + g(1) }
fn local() -> felt252 { let g = |x| x + 1; f(1) + g(2) }
`},
			want: []string{"param > a.cairo:g", "local > a.cairo:f"},
		},
	})
}

// TestDNestedFunction: a function declared in another is reached from inside
// that one and from nowhere else, whatever the module has under the name.
func TestDNestedFunction(t *testing.T) {
	files := map[string]string{
		"lib.d": `module lib;
int outer() { int helper(int y) { return y; } return helper(3); }
int other() { return helper(1); }
int over() { int same() { return 1; } return same(); }
int same() { return 2; }
int uses() { return same(); }
`,
		"app.d": "module app;\nimport lib;\nint run() { return helper(1) + same() + outer(); }\n",
	}
	runScopeCases(t, []scopeCase{
		{name: "module", in: "lib.d", files: files, want: []string{
			"outer > lib.d:outer.<locals>.helper", "over > lib.d:over.<locals>.same", "uses > lib.d:same",
		}},
		{name: "importer", in: "app.d", files: files, want: []string{"run > lib.d:same", "run > lib.d:outer"}},
	})
}
