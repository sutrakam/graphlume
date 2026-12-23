package pipeline

import "testing"

// TestResolvedTierHeritageEdges checks, for each resolved-tier language whose
// supertypes are read, that the clause becomes an edge between the two
// declarations.
func TestResolvedTierHeritageEdges(t *testing.T) {
	cases := map[string]heritageCase{
		"cuda": {
			files: map[string]string{"a.cu": "class BaseB {};\nclass ClsC : public BaseB {};\n"},
			want:  []string{"EXTENDS a.cu:ClsC -> a.cu:BaseB"},
		},
		"hlsl": {
			files: map[string]string{"a.hlsl": "struct BaseS { float f; };\nstruct StructS : BaseS { float g; };\n"},
			want:  []string{"EXTENDS a.hlsl:StructS -> a.hlsl:BaseS"},
		},
		"crystal": {
			files: map[string]string{"a.cr": "module MixM\nend\nclass BaseB\nend\nclass ClsC < BaseB\n  include MixM\nend\n"},
			want:  []string{"EXTENDS a.cr:ClsC -> a.cr:BaseB", "IMPLEMENTS a.cr:ClsC -> a.cr:MixM"},
		},
		"d": {
			files: map[string]string{"a.d": "module a;\ninterface IfaceI {}\nclass BaseB {}\nclass ClsC : BaseB, IfaceI {}\n"},
			want:  []string{"EXTENDS a.d:ClsC -> a.d:BaseB", "EXTENDS a.d:ClsC -> a.d:IfaceI"},
		},
		"fortran": {
			files: map[string]string{"a.f90": "module mod_n\n  type :: base_b\n  end type base_b\n  type, extends(base_b) :: cls_c\n  end type cls_c\nend module mod_n\n"},
			want:  []string{"EXTENDS a.f90:mod_n.cls_c -> a.f90:mod_n.base_b"},
		},
		"fsharp": {
			files: map[string]string{"a.fs": "namespace ModN\ntype IfaceI =\n  abstract member SigM: unit -> unit\ntype BaseB() =\n  member this.B() = ()\ntype ClsC() =\n  inherit BaseB()\n  interface IfaceI with\n    member this.SigM() = ()\n"},
			want:  []string{"EXTENDS a.fs:ModN.ClsC -> a.fs:ModN.BaseB", "IMPLEMENTS a.fs:ModN.ClsC -> a.fs:ModN.IfaceI"},
		},
		"gdscript": {
			files: map[string]string{
				"base.gd": "class_name BaseB\nfunc b():\n\tpass\n",
				"a.gd":    "class_name ClsC\nextends BaseB\nfunc m():\n\tpass\n",
			},
			want: []string{"EXTENDS a.gd:ClsC -> base.gd:BaseB"},
		},
		"graphql": {
			files: map[string]string{"a.graphql": "interface IfaceI { id: ID! }\ntype ClsC implements IfaceI { id: ID! }\n"},
			want:  []string{"IMPLEMENTS a.graphql:ClsC -> a.graphql:IfaceI"},
		},
		"julia": {
			files: map[string]string{"a.jl": "abstract type AbsA end\nstruct StructS <: AbsA\n  x::Int\nend\n"},
			want:  []string{"EXTENDS a.jl:StructS -> a.jl:AbsA"},
		},
		"matlab": {
			files: map[string]string{
				"BaseB.m": "classdef BaseB\n  methods\n    function b(obj)\n    end\n  end\nend\n",
				"ClsC.m":  "classdef ClsC < BaseB\n  methods\n    function m(obj)\n    end\n  end\nend\n",
			},
			want: []string{"EXTENDS ClsC.m:ClsC -> BaseB.m:BaseB"},
		},
		"objc": {
			files: map[string]string{"a.m": "#import <Foundation/Foundation.h>\n@protocol OtherP\n- (void)o;\n@end\n@protocol ProtoP <OtherP>\n- (void)sigM;\n@end\n@interface ClsC : NSObject <ProtoP>\n- (void)methM;\n@end\n"},
			want:  []string{"EXTENDS a.m:ProtoP -> a.m:OtherP", "IMPLEMENTS a.m:ClsC -> a.m:ProtoP"},
		},
		"ocaml": {
			files: map[string]string{"a.ml": "class base_b = object\n  method b = 1\nend\nclass cls_c = object\n  inherit base_b\n  method m = 1\nend\n"},
			want:  []string{"EXTENDS a.ml:cls_c -> a.ml:base_b"},
		},
		"powershell": {
			files: map[string]string{"a.ps1": "class BaseB {\n  [void] B() {}\n}\nclass ClsC : BaseB {\n  [void] M() {}\n}\n"},
			want:  []string{"EXTENDS a.ps1:ClsC -> a.ps1:BaseB"},
		},
		"elixir": {
			files: map[string]string{"a.ex": "defmodule BehB do\n  @callback run() :: :ok\nend\ndefmodule ClsC do\n  @behaviour BehB\n  def run(), do: :ok\nend\n"},
			want:  []string{"IMPLEMENTS a.ex:ClsC -> a.ex:BehB"},
		},
		"haskell": {
			files: map[string]string{"A.hs": "module A where\nclass SuperS a where\n  sup :: a -> Int\nclass SuperS a => SubS a where\n  sub :: a -> Int\ndata TypT = TypT\ninstance SuperS TypT where\n  sup _ = 1\ninstance SuperS [a] where\n  sup _ = 2\n"},
			want:  []string{"EXTENDS A.hs:SubS -> A.hs:SuperS", "IMPLEMENTS A.hs:TypT -> A.hs:SuperS"},
		},
		"erlang": {
			files: map[string]string{
				"src/beh_b.erl": "-module(beh_b).\n-callback run() -> ok.\n",
				"src/cls_c.erl": "-module(cls_c).\n-behaviour(beh_b).\n-export([run/0]).\nrun() -> ok.\n",
			},
			want: []string{"IMPLEMENTS src/cls_c.erl:cls_c -> src/beh_b.erl:beh_b"},
		},
		"perl": {
			files: map[string]string{"lib/A.pm": "package BaseB;\nsub new { 1 }\npackage MixM;\nsub mix { 1 }\npackage ClsC;\nuse parent -norequire, 'BaseB';\nour @ISA = ('MixM');\nsub run { 1 }\npackage ClsD;\nuse Mojo::Base 'BaseB', -signatures;\n1;\n"},
			want:  []string{"EXTENDS lib/A.pm:ClsC -> lib/A.pm:BaseB", "EXTENDS lib/A.pm:ClsC -> lib/A.pm:MixM", "EXTENDS lib/A.pm:ClsD -> lib/A.pm:BaseB"},
		},
		"r": {
			files: map[string]string{"R/a.R": "setClass(\"BaseB\", representation(x = \"numeric\"))\nsetClass(\"ClsC\", contains = \"BaseB\")\nsetClass(\"ClsD\", contains = c(\"BaseB\"))\nGenG <- R6Class(\"GenG\", public = list())\nSubS <- R6::R6Class(\"SubS\", inherit = GenG)\n"},
			want:  []string{"EXTENDS R/a.R:ClsC -> R/a.R:BaseB", "EXTENDS R/a.R:ClsD -> R/a.R:BaseB", "EXTENDS R/a.R:SubS -> R/a.R:GenG"},
		},
		"clojure": {
			files: map[string]string{"src/a/core.clj": "(ns a.core)\n(defprotocol Greet (hello [this]))\n(defrecord Person [name] Greet (hello [this] name))\n"},
			want:  []string{"IMPLEMENTS src/a/core.clj:Person -> src/a/core.clj:Greet"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) { checkHeritage(t, tc) })
	}
}
