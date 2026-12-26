package pipeline

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestCallsOfTheSmallerLanguages: a call written in the file that defines the
// function is linked to it, and what only looks like a call is not.
func TestCallsOfTheSmallerLanguages(t *testing.T) {
	high := model.ConfidenceHigh
	for name, c := range map[string]struct {
		files  map[string]string
		want   []want
		forbid []want
	}{
		"fish": {
			files: map[string]string{"a.fish": "function helper\n  echo hi\nend\nfunction main\n  helper one; and other\n  set x (inner a)\nend\nfunction other\nend\nfunction inner\nend\nfunction unused\n  echo helper\n  ./helper\nend\n"},
			want: []want{
				{"a.fish:main", "a.fish:helper", high}, {"a.fish:main", "a.fish:other", high}, {"a.fish:main", "a.fish:inner", high},
			},
			forbid: []want{{Src: "a.fish:unused", Dst: "a.fish:helper"}},
		},
		"commonlisp": {
			files: map[string]string{"a.lisp": `(defun total (x) (+ x 1))
(defun direct () (let ((y (TOTAL 2))) (when y (total y))))
(defun in-cond (x) (cond ((total x) 1) (t 2)))
(defun bound () (let ((total 1)) total))
(defun param (&key (total 1)) total)
(defun clause (x) (case x (total 1)))
(defun quoted () '(total 1))
(defun opened () (with-open-file (total "x") 1))
(defun local () (flet ((total (x) x)) (total 1)))
(defclass thing () ((total :initarg :total)))
`},
			want: []want{{"a.lisp:direct", "a.lisp:total", high}, {"a.lisp:in-cond", "a.lisp:total", high}},
			forbid: []want{
				{Src: "a.lisp:bound", Dst: "a.lisp:total"}, {Src: "a.lisp:param", Dst: "a.lisp:total"},
				{Src: "a.lisp:clause", Dst: "a.lisp:total"}, {Src: "a.lisp:quoted", Dst: "a.lisp:total"},
				{Src: "a.lisp:opened", Dst: "a.lisp:total"}, {Src: "a.lisp:local", Dst: "a.lisp:total"},
				{Src: "a.lisp:thing", Dst: "a.lisp:total"},
			},
		},
		"elisp": {
			files: map[string]string{"a.el": `(defun total (x) (+ x 1))
(defun direct () (let ((y (total 2))) (if y (total y))))
(defun in-cond (x) (cond ((total x) 1) (t 2)))
(defun bound () (let ((total 1)) total))
(defun clause () (condition-case nil 1 (total 2)))
(defun quoted () '(total 1))
(defun local () (cl-flet ((total (x) x)) (total 1)))
(defun buffer () (with-current-buffer (total 1) 2))
`},
			want: []want{{"a.el:direct", "a.el:total", high}, {"a.el:in-cond", "a.el:total", high}, {"a.el:buffer", "a.el:total", high}},
			forbid: []want{
				{Src: "a.el:bound", Dst: "a.el:total"}, {Src: "a.el:clause", Dst: "a.el:total"},
				{Src: "a.el:quoted", Dst: "a.el:total"}, {Src: "a.el:local", Dst: "a.el:total"},
			},
		},
		"pascal": {
			files: map[string]string{"a.pas": `program a;
procedure Reset;
begin
end;
function Area(r: Integer): Integer;
begin
  Area := r;
end;
procedure Main;
var x: Integer;
begin
  reset;
  x := Area(2);
end;
begin
  Main;
end.
`},
			want: []want{{"a.pas:Main", "a.pas:Reset", high}, {"a.pas:Main", "a.pas:Area", high}, {"a.pas:a", "a.pas:Main", high}},
		},
		"pascal unit": {
			files: map[string]string{"b.pas": "unit b;\ninterface\ntype\n  TBox = class\n    procedure Open;\n    procedure Run;\n  end;\nprocedure Start;\nimplementation\nprocedure Start;\nbegin\nend;\nprocedure TBox.Open;\nbegin\nend;\nprocedure TBox.Run;\nbegin\n  Open;\n  Start;\n  Query.Free;\nend;\nend.\n"},
			want:  []want{{"b.pas:TBox.Run", "b.pas:TBox.Open", high}, {"b.pas:TBox.Run", "b.pas:Start", high}},
		},
		"rego": {
			files: map[string]string{"a.rego": "package a.b\n\nis_admin(u) if {\n  u.role == \"admin\"\n}\n\nis_admin(u) if {\n  u.root\n}\n\nallow if {\n  is_admin(input.user)\n}\n"},
			want:  []want{{"a.rego:allow", "a.rego:is_admin", high}},
		},
		"swift": {
			files: map[string]string{"a.swift": `func ready(_ s: String) -> Bool { return true }
func size(_ n: Int) -> Int { return n }
struct Box { func open(_ n: Int) -> Bool { return true } }
func a() { if !ready("x") { return } }
func b() -> Int { return -size(1) }
func c(box: Box) { if !box.open(1) { return } }
`},
			want: []want{{"a.swift:a", "a.swift:ready", high}, {"a.swift:b", "a.swift:size", high}, {"a.swift:c", "a.swift:Box.open", high}},
		},
		"zig": {
			files: map[string]string{"a.zig": `const std = @import("std");
fn ready(n: u32) bool { return n > 1; }
const Box = struct { fn open(self: Box) bool { _ = self; return true; } };
fn a() bool { if (!ready(3)) return false; return true; }
test "b" { try std.testing.expect(!ready(5)); }
fn c(box: Box) bool { return !Box.open(box); }
`},
			want: []want{{"a.zig:a", "a.zig:ready", high}, {"a.zig:test \"b\"", "a.zig:ready", high}, {"a.zig:c", "a.zig:Box.open", high}},
		},
		"php": {
			files: map[string]string{
				"a.php": "<?php\nnamespace Lib;\nfunction make() { return 1; }\nfunction a() { return \\Lib\\make(); }\nfunction b() { return namespace\\make(); }\n",
				"b.php": "<?php\nfunction helper() { return 1; }\nfunction c() { return \\helper(); }\n",
				"c.php": "<?php\nnamespace Other;\nfunction helper() { return 2; }\nfunction d() { return \\helper(); }\n",
			},
			want: []want{
				{"a.php:a", "a.php:make", high}, {"a.php:b", "a.php:make", high},
				{"b.php:c", "b.php:helper", high},
			},
			forbid: []want{{Src: "c.php:d", Dst: "helper"}},
		},
		"rust": {
			files: map[string]string{"a.rs": `fn load(a: u8) -> u8 { a }
struct S;
impl S { fn run(&self) -> u8 { 1 } fn go(&self) { join!(self.run()); } }
fn a() { tokio::join!(load(1), load(load(2))); }
fn b() { let x = assert_err!(crate::load(1)); }
fn c() { let t = quote! { load(1) }; }
fn d() { css! { #[load(1)] } }
`},
			want: []want{{"a.rs:a", "a.rs:load", high}, {"a.rs:b", "a.rs:load", model.ConfidenceMedium}, {"a.rs:S.go", "a.rs:S.run", high}},
			forbid: []want{
				{Src: "a.rs:c", Dst: "a.rs:load"}, {Src: "a.rs:d", Dst: "a.rs:load"},
			},
		},
		"clojure": {
			files: map[string]string{"test/a_test.clj": "(ns a-test (:require [clojure.test :refer [deftest is]]))\n(defn total [x] x)\n(deftest totals (is (= 1 (total 1))))\n"},
			want:  []want{{"test/a_test.clj:totals", "test/a_test.clj:total", high}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			scoreEdges(t, langEdges(t, c.files), c.want, c.forbid, nil)
		})
	}
}

// TestTablesAfterPsqlCommands: a psql line ends with the line, so the statement
// after it is read, and the rows of a COPY are not.
func TestTablesAfterPsqlCommands(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	writeTree(t, root, map[string]string{"schema.sql": "\\echo it's\nCREATE TABLE first (a int);\n\\if :x\nCREATE VIEW seen AS SELECT a FROM first;\n\\endif\nCOPY first (a) FROM stdin;\nit's (\n\\.\nCREATE TABLE last (b int);\nCREATE FUNCTION f() RETURNS int AS $$ SELECT 1 $$ LANGUAGE sql;\n"})
	reg, runID, _ := indexTree(t, root, t.TempDir()+"/index.db")
	syms, err := reg.Symbols(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, s := range syms {
		got[s.Name] = s.Range.Start.Line
	}
	for name, line := range map[string]int{"first": 2, "seen": 4, "last": 9, "f": 10} {
		if got[name] != line {
			t.Errorf("%s: line %d, want %d (0 is missing)", name, got[name], line)
		}
	}
}
