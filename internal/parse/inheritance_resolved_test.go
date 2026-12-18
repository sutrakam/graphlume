package parse

import "testing"

// Supertype references of the resolved-tier languages in
// inheritance_resolved.go: what each query captures and what it leaves alone.

func TestInheritanceReferencesResolvedTierLanguages(t *testing.T) {
	cases := []struct {
		name, file, src string
		want            []string
	}{
		{
			// CUDA is C++ with kernels: a base clause is what it is in C++.
			name: "cuda_base_clause",
			file: "a.cu",
			src:  "class ClsC : public BaseB, private ns::OtherO {};\nstruct Plain {};\n",
			want: []string{"EXTENDS:BaseB", "EXTENDS:OtherO"},
		},
		{
			name: "hlsl_base_clause",
			file: "a.hlsl",
			src:  "class ClsC : IfaceI { float SigM() { return 1; } };\nstruct StructS : BaseS { float f; };\nstruct Plain { float g; };\n",
			want: []string{"EXTENDS:IfaceI", "EXTENDS:BaseS"},
		},
		{
			// A superclass is EXTENDS and a module mixed in with include or
			// extend is IMPLEMENTS, as in Ruby. A qualified or generic
			// superclass is one node holding the whole path, which names no
			// symbol, and is not read.
			name: "crystal_superclass_and_mixins",
			file: "a.cr",
			src: `class ClsC < BaseB
  include MixM
  extend ExtE
  def run
    include_me(Thing)
  end
end
struct StructS < AbsS
end
struct Qual < Ns::AbsS(Int32)
end
module ModM
  include IncI
end
class Plain
end
`,
			want: []string{"EXTENDS:BaseB", "IMPLEMENTS:MixM", "IMPLEMENTS:ExtE", "EXTENDS:AbsS", "IMPLEMENTS:IncI"},
		},
		{
			// D lists a base class and interfaces together; like C++ all are
			// EXTENDS. A qualified or instantiated base is its last name.
			name: "d_base_classes",
			file: "a.d",
			src:  "class ClsC : BaseB, IfaceI {}\ninterface SubI : IfaceI {}\nclass GenG(T) : pkg.Base!T {}\nclass Plain {}\n",
			want: []string{"EXTENDS:BaseB", "EXTENDS:IfaceI", "EXTENDS:IfaceI", "EXTENDS:Base"},
		},
		{
			name: "fortran_extends",
			file: "a.f90",
			src: `module mod_n
  type :: base_b
  end type base_b
  type, extends(base_b) :: cls_c
  end type cls_c
  type, abstract, extends(cls_c), public :: sub_s
  end type
end module mod_n
`,
			want: []string{"EXTENDS:base_b", "EXTENDS:cls_c"},
		},
		{
			// inherit is EXTENDS, `interface I with` IMPLEMENTS; a qualified
			// name is its last segment.
			name: "fsharp_inherit_and_interface",
			file: "a.fs",
			src: `namespace ModN
type IfaceI =
  abstract member SigM: unit -> unit
type ClsC() =
  inherit BaseB()
  interface IfaceI with
    member this.SigM() = ()
  interface System.IDisposable with
    member this.Dispose() = ()
type SubI =
  inherit IfaceI
`,
			want: []string{"EXTENDS:BaseB", "IMPLEMENTS:IfaceI", "IMPLEMENTS:IDisposable", "EXTENDS:IfaceI"},
		},
		{
			// A script extends a class by name, and so does an inner class. A
			// script extended by path names a file, which the import records.
			name: "gdscript_extends",
			file: "a.gd",
			src:  "class_name ClsC\nextends BaseB\nclass InnerI extends OtherO:\n\tpass\n",
			want: []string{"EXTENDS:BaseB", "EXTENDS:OtherO"},
		},
		{
			name: "graphql_implements",
			file: "a.graphql",
			src: `interface SubI implements IfaceI { id: ID! }
type ClsC implements IfaceI & OtherI { id: ID! other: OtherT }
extend type ClsC implements ThirdI { extF: Int }
type Plain { id: ID! }
`,
			want: []string{"IMPLEMENTS:IfaceI", "IMPLEMENTS:IfaceI", "IMPLEMENTS:OtherI", "IMPLEMENTS:ThirdI"},
		},
		{
			// `<:` in the head of a type declaration names its supertype; a
			// parameterised or qualified one is its name. `<:` in a where
			// clause or an expression is not a declaration.
			name: "julia_subtype",
			file: "a.jl",
			src: `abstract type AbsA <: SuperS end
struct StructS{T} <: Mod.AbsA{T}
end
mutable struct MutM <: AbsA end
struct Par{T<:Real} <: Gen{T} end
struct Plain end
f(x) = x <: Other
`,
			want: []string{"EXTENDS:SuperS", "EXTENDS:AbsA", "EXTENDS:AbsA", "EXTENDS:Gen"},
		},
		{
			name: "matlab_superclasses",
			file: "ClsC.m",
			src:  "classdef ClsC < BaseB & pkg.MixM\n  methods\n    function methM(obj)\n    end\n  end\nend\n",
			want: []string{"EXTENDS:BaseB", "EXTENDS:MixM"},
		},
		{
			// The superclass was read before; the protocols a class or a
			// category adopts are IMPLEMENTS, and a protocol extends the
			// protocols it lists.
			name: "objc_protocols",
			file: "a.m",
			src: `#import <Foundation/Foundation.h>
@protocol ProtoP <NSObject, OtherP>
- (void)sigM;
@end
@interface ClsC : BaseB <ProtoP, SecondP>
- (void)methM;
@end
@interface ClsC (CatC) <ThirdP>
@end
@implementation ClsC
- (void)methM {}
@end
`,
			want: []string{"EXTENDS:NSObject", "EXTENDS:OtherP", "EXTENDS:BaseB", "IMPLEMENTS:ProtoP", "IMPLEMENTS:SecondP", "IMPLEMENTS:ThirdP"},
		},
		{
			name: "ocaml_inherit",
			file: "a.ml",
			src: `class cls_c = object (self)
  inherit base_b
  inherit [int] Mod.gen_g 1 as super
  method meth_m = 1
end
class type iface_i = object inherit sup_i method sig_m : int end
class plain = object end
`,
			want: []string{"EXTENDS:base_b", "EXTENDS:gen_g", "EXTENDS:sup_i"},
		},
		{
			// PowerShell lists a base class and interfaces together.
			name: "powershell_bases",
			file: "a.ps1",
			src:  "class ClsC : BaseB, IfaceI {\n  [void] MethM() {}\n}\nclass Plain {\n  [void] M() {}\n}\n",
			want: []string{"EXTENDS:BaseB", "EXTENDS:IfaceI"},
		},
		{
			name: "elixir_behaviour",
			file: "a.ex",
			src: `defmodule ModN.ClsC do
  @behaviour BehB
  @behaviour Ns.OtherB
  @moduledoc "x"
  use GenServer
  def fn_top(a), do: a
end
`,
			want: []string{"IMPLEMENTS:BehB", "IMPLEMENTS:Ns.OtherB"},
		},
		{
			// A class's context names its superclasses. An instance's context
			// is a constraint on a type variable and is not read.
			name: "haskell_superclasses",
			file: "a.hs",
			src: `module ModN where
class (Eq a, Show a) => ClsC a where
  sigM :: a -> Int
class SuperS a => SubS a
class Plain a
instance Show a => ClsC (Maybe a) where
  sigM _ = 1
`,
			want: []string{"EXTENDS:Eq", "EXTENDS:Show", "EXTENDS:SuperS"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checkSupertypes(t, parseDetected(t, tc.file, tc.src), tc.want)
		})
	}
}
