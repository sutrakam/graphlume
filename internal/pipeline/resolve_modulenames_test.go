package pipeline

import "testing"

// TestReScriptOwnModule: `Helper.go()` is the module Helper around the call,
// before one of another file.
func TestReScriptOwnModule(t *testing.T) {
	files := map[string]string{
		"A.res": "module Helper = {\n  let go = x => x\n}\nlet run = () => Helper.go(1)\n",
		"B.res": "module Helper = {\n  let go = x => x\n}\nlet run = () => Helper.go(1)\n" +
			"module In = {\n  module Helper = {\n    let go = x => x\n  }\n  let run = () => Helper.go(1)\n}\n",
		"C.res": "let run = () => A.Helper.go(1)\nlet none = () => Helper.go(1)\n",
	}
	runScopeCases(t, []scopeCase{
		{name: "own", in: "A.res", files: files, want: []string{"run > A.res:Helper.go"}},
		{name: "nested", in: "B.res", files: files, want: []string{"run > B.res:Helper.go", "In.run > B.res:In.Helper.go"}},
		{name: "other file", in: "C.res", files: files, want: []string{"run > A.res:Helper.go"}},
	})
}

// TestFortranUseAndSubmodule: a name brought in under another is what the module
// calls it; a `use` holds in the unit it is written in; and a submodule sees what
// the module and submodule it extends declare.
func TestFortranUseAndSubmodule(t *testing.T) {
	files := map[string]string{
		"m.f90": `module m
  private :: hidden
  interface
    module subroutine work(x)
      real :: x
    end subroutine
  end interface
contains
  real function s(x)
    real :: x
    s = x
  end function
  real function t(x)
    real :: x
    t = x
  end function
  subroutine hidden()
  end subroutine
end module
`,
		"p.f90": "program p\n  use m, only: s2 => s\n  real :: y\n  y = s2(1.0)\nend program\n",
		"q.f90": `subroutine all()
  use m, t2 => t
  y = t2(1.0) + s(1.0)
end subroutine
subroutine gone()
  use m, t2 => t
  y = t(1.0)
end subroutine
subroutine without()
  y = s(1.0)
end subroutine
`,
		"sub.f90": `submodule (m) impl
contains
  module subroutine work(x)
    real :: x
    call hidden()
    call own()
  end subroutine
  subroutine own()
  end subroutine
end submodule
`,
		"deep.f90": "submodule (m:impl) deep\ncontains\n  subroutine deeper()\n    call own()\n    call hidden()\n  end subroutine\nend submodule\n",
	}
	runScopeCases(t, []scopeCase{
		{name: "renamed in a list", in: "p.f90", files: files, want: []string{"p > m.f90:m.s"}},
		{name: "renamed", in: "q.f90", files: files, want: []string{"all > m.f90:m.t", "all > m.f90:m.s"}},
		{name: "submodule", in: "sub.f90", files: files, want: []string{
			"impl.work > m.f90:m.<private>.hidden", "impl.work > sub.f90:impl.own",
		}},
		{name: "submodule of a submodule", in: "deep.f90", files: files, want: []string{
			"deep.deeper > sub.f90:impl.own", "deep.deeper > m.f90:m.<private>.hidden",
		}},
	})
}

// TestCMakeHelperOfTheRoot: a helper the top file includes is a command in every
// directory it enters.
func TestCMakeHelperOfTheRoot(t *testing.T) {
	files := map[string]string{
		"CMakeLists.txt":          "include(cmake/all.cmake)\nlist(APPEND CMAKE_MODULE_PATH cmake)\ninclude(Extra)\nadd_subdirectory(app)\nadd_subdirectory(lib)\n",
		"cmake/all.cmake":         "include(${CMAKE_CURRENT_LIST_DIR}/helpers.cmake)\n",
		"cmake/helpers.cmake":     "function(add_thing name)\nendfunction()\n",
		"cmake/Extra.cmake":       "function(add_extra name)\nendfunction()\n",
		"cmake/unused.cmake":      "function(add_unused name)\nendfunction()\n",
		"other/cmake/again.cmake": "function(add_thing name)\nendfunction()\n",
		"lib/CMakeLists.txt":      "function(from_lib)\nendfunction()\n",
		"app/CMakeLists.txt":      "function(run)\n  add_thing(a)\n  add_extra(a)\n  add_unused(a)\n  from_lib()\nendfunction()\n",
	}
	runScopeCases(t, []scopeCase{{name: "cmake", in: "app/CMakeLists.txt", files: files, want: []string{
		"run > cmake/helpers.cmake:add_thing medium", "run > cmake/Extra.cmake:add_extra medium",
		"run > cmake/unused.cmake:add_unused low", "run > lib/CMakeLists.txt:from_lib low",
	}}})
}
