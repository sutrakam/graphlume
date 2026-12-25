package parse

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/grammarset"
)

// parseNamed parses src with a language's parser, chosen by name.
func parseNamed(t *testing.T, language, path, src string) *Result {
	t.Helper()
	p, err := parserForLanguage(language)
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.Parse(context.Background(), path, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// fixtureFile parses a file of the conformance fixtures.
func fixtureFile(t *testing.T, language, name string) *Result {
	t.Helper()
	src, err := os.ReadFile(filepath.Join(langFixtureRoot, language, name))
	if err != nil {
		t.Fatal(err)
	}
	return parseNamed(t, language, name, string(src))
}

// TestMembersOfUncommonLanguagesAreQualified: a member is named by the type or the
// module it belongs to, wherever it is defined, so two types' methods are two
// names. The part of the qualified name after the file is compared.
func TestMembersOfUncommonLanguagesAreQualified(t *testing.T) {
	for _, tc := range []struct {
		language, file string
		want           []string
	}{
		{"cairo", "counter.cairo", []string{"ICounter.get", "Counter.CounterImpl.get", "Counter.START", "math.double"}},
		{"thrift", "calc.thrift", []string{"Calculator.calculate", "Extended.evaluate", "Operation.ADD"}},
		{"hack", "user.hack", []string{"User.MAX", "Greets.greet", "Color.RED", "Flag.ON", "Base.TValue"}},
		{"mojo", "shapes.mojo", []string{"Point.Unit", "Point.make", "Shape.area"}},
		{"squirrel", "shapes.nut", []string{"Point.outside", "Base.make", "Base.constructor", "Color.Red", "Point.x"}},
		{"v", "shapes.v", []string{"Point.area", "Point.move", "Point.new", "Point.+", "Shape.area", "Color.red"}},
		{"cuda", "members.cu", []string{"Ctx.run", "Ctx.Ctx", "Ctx.data", "Ctx.kernel", "Ctx.size"}},
		{"arduino", "objects.ino", []string{"Motor.on", "Motor.Motor", "Motor.turbo"}},
		{"arduino", "types.ino", []string{"Sensor.read", "Sensor.~Sensor"}},
		{"pascal", "cart.pas", []string{"TCart.Go", "TBasket.Go", "TCart.FTotal"}},
		{"crystal", "macros.cr", []string{"Store.after_macro", "Store.platform", "Store.build", "Store.last_method", "Store.@count"}},
		{"d", "constants.d", []string{"S.Z", "S.c1", "S.f"}},
	} {
		res := fixtureFile(t, tc.language, tc.file)
		got := map[string]bool{}
		for _, s := range res.Symbols {
			got[s.FQN[strings.LastIndexByte(s.FQN, ':')+1:]] = true
		}
		for _, w := range tc.want {
			if !got[w] {
				t.Errorf("%s: no symbol qualified as %s; have %v", tc.file, w, got)
			}
		}
	}

	res := parseNamed(t, "haxe", "Main.hx", "class Main {\n  public function new() {}\n}\n\nabstract Id(Int) from Int {\n  public inline function new(i:Int) { this = i; }\n}\n")
	got := map[string]bool{}
	for _, s := range res.Symbols {
		got[s.FQN] = true
	}
	for _, w := range []string{"Main.hx:Main.new", "Main.hx:Id.new"} {
		if !got[w] {
			t.Errorf("haxe: no symbol %s; have %v", w, got)
		}
	}
}

// TestReferencesOfUncommonLanguages: what each file calls, extends and imports, and
// nothing a comment or a string spells.
func TestReferencesOfUncommonLanguages(t *testing.T) {
	refs := func(res *Result) map[string]bool {
		out := map[string]bool{}
		for _, r := range res.References {
			out[strings.TrimPrefix(r.Kind, "reference.")+" "+r.Name] = true
		}
		return out
	}
	for _, tc := range []struct {
		language, file string
		want, never    []string
	}{
		{"thrift", "calc.thrift", []string{"extends SharedService", "extends Calculator"}, []string{"extends shared"}},
		{"squirrel", "shapes.nut", []string{"extends Base", "call helper", "call inner"}, []string{"call make", "extends geo"}},
		{"cuda", "members.cu", []string{"call maxv", "call warm"}, nil},
		{"fortran", "legacy.f", []string{"call COMPUT", "call SCALED"}, []string{"call FAKE", "call FAKE2", "call FAKE3", "call C", "call TRACE"}},
		{"cobol", "embedded.cbl", []string{"call LOAD-PARA", "call CHECK-PARA"}, []string{"call COMMENTED"}},
		{"cobol", "free.cob", []string{"call finish-para"}, []string{"call commented-out"}},
		{"cairo", "counter.cairo", []string{"call add", "call check"}, []string{"call commented_out"}},
	} {
		got := refs(fixtureFile(t, tc.language, tc.file))
		for _, w := range tc.want {
			if !got[w] {
				t.Errorf("%s: no reference %q; have %v", tc.file, w, got)
			}
		}
		for _, n := range tc.never {
			if got[n] {
				t.Errorf("%s: reference %q comes from no code", tc.file, n)
			}
		}
	}

	// A base written with a qualifier is not the one of that name in this file.
	for _, tc := range [][3]string{
		{"thrift", "calc.thrift", "shared.SharedService"}, {"squirrel", "shapes.nut", "geo.Base"},
	} {
		found := false
		for _, r := range fixtureFile(t, tc[0], tc[1]).References {
			found = found || r.Kind == "reference.extends" && r.Receiver+"."+r.Name == tc[2]
		}
		if !found {
			t.Errorf("%s: no base %s with its qualifier", tc[1], tc[2])
		}
	}

	res := parseNamed(t, "gdscript", "player.gd", "class_name Player extends \"res://base.gd\"\n\nfunc go():\n\tpass\n")
	if len(res.Imports) != 1 || res.Imports[0].Path != "base" {
		t.Errorf("gdscript: class_name and extends on one line gave the imports %+v, want base", res.Imports)
	}
}

// TestCobolParagraphHoldsItsStatements: a paragraph runs to the next header, so what
// it performs is its own and not the program's.
func TestCobolParagraphHoldsItsStatements(t *testing.T) {
	want := map[string][2]int{
		"embedded.cbl MAIN-PARA": {12, 20}, "embedded.cbl LOAD-PARA": {21, 26}, "embedded.cbl CHECK-PARA": {29, 30},
		"free.cob main-logic": {10, 17}, "free.cob start-para": {11, 15}, "free.cob finish-para": {16, 17},
	}
	for _, file := range []string{"embedded.cbl", "free.cob"} {
		for _, s := range fixtureFile(t, "cobol", file).Symbols {
			lines, ok := want[file+" "+s.Name]
			if !ok {
				continue
			}
			delete(want, file+" "+s.Name)
			if got := [2]int{s.Range.Start.Line, s.Range.End.Line}; got != lines {
				t.Errorf("%s %s spans lines %v, want %v", file, s.Name, got, lines)
			}
		}
	}
	for name := range want {
		t.Errorf("%s was not found", name)
	}
}

// TestAdjustedTextKeepsTheWrittenOne: what is changed for the grammar's sake shows in
// no name, signature or column.
func TestAdjustedTextKeepsTheWrittenOne(t *testing.T) {
	res := parseNamed(t, "cairo", "a.cairo", "pub mod a {\n    pub(crate) fn f(x: felt252) {}\n}\n")
	if len(res.Symbols) != 2 || !strings.Contains(res.Symbols[1].Signature, "pub(crate) fn f") {
		t.Errorf("cairo: %+v", res.Symbols)
	}
	res = parseNamed(t, "squirrel", "a.nut", "class A extends b.C {\n  static function go() {}\n}\n")
	if len(res.Symbols) != 2 || !strings.Contains(res.Symbols[1].Signature, "static function go") {
		t.Errorf("squirrel: %+v", res.Symbols)
	}
	// Free format has no margin: a column is the file's own, on a line cut short too.
	long := `call "PROGRAM-NAME" using "` + strings.Repeat("x", 60) + `" "y".`
	src := "identification division.\nprogram-id. p.\nprocedure division.\nstart-para.\n  " + long + "\n  perform start-para.\n"
	res = parseNamed(t, "cobol", "p.cob", src)
	// CALL is placed at its statement and PERFORM at the name it performs.
	want := map[string]int{"PROGRAM-NAME": 2, "start-para": 10}
	for _, r := range res.References {
		if r.Range.Start.Col != want[r.Name] {
			t.Errorf("cobol: %s is in column %d, want %d", r.Name, r.Range.Start.Col, want[r.Name])
		}
	}
	if len(res.References) != 2 {
		t.Errorf("cobol: references %+v, want two", res.References)
	}
}

// TestFixedFormIsReadByExtensionAndContent: free form in a .f file and any .f90 are
// left as they are.
func TestFixedFormIsReadByExtensionAndContent(t *testing.T) {
	free := "module m\ncontains\nsubroutine s(a, &\n  b)\nend subroutine\nend module\n"
	fixed := "      SUBROUTINE S(A,\n     &  B)\nC     X\n      END\n"
	for _, tc := range []struct {
		path, src string
		want      bool
	}{
		{"a.f", fixed, true}, {"A.FOR", fixed, true}, {"a.f", free, false}, {"a.f90", fixed, false}, {"a.f", "", false},
	} {
		out, columns, ok := fortranFreeForm(tc.path, []byte(tc.src))
		if ok != tc.want {
			t.Errorf("%s: read as fixed form is %v, want %v", tc.path, ok, tc.want)
		}
		if ok && (columns != nil || bytes.Count(out, []byte("\n")) != strings.Count(tc.src, "\n")) {
			t.Errorf("%s: lines or columns moved:\n%s", tc.path, out)
		}
	}
}

// TestCobolFormatIsToldByTheFirstHeading: where the first heading that is no comment
// starts says which format a program is in.
func TestCobolFormatIsToldByTheFirstHeading(t *testing.T) {
	for src, free := range map[string]bool{
		"identification division.\n":                             true,
		"*> the program-id is below\n  id division.\n":           true,
		"       IDENTIFICATION DIVISION.\n":                      false,
		"000100 IDENTIFICATION DIVISION.\n":                      false,
		"      * PROGRAM-ID.\n       IDENTIFICATION DIVISION.\n": false,
		"\tIDENTIFICATION DIVISION.\n":                           false,
		"       >>SOURCE FORMAT IS FREE\n       ID DIVISION.\n":  true,
		"      $SET SOURCEFORMAT\"FREE\"\n       ID DIVISION.\n": true,
		"       01 WS-REC.\n":                                    false,
	} {
		if got := cobolFreeFormat([]byte(src)); got != free {
			t.Errorf("free format is %v for %q, want %v", got, src, free)
		}
	}
}

// TestSlowGrammarsHaveSmallQueries: the runtime analyses a query pattern by pattern
// against the grammar's tables when it first runs, seconds of it for these two when
// they had a pattern for each scope a definition can be in.
func TestSlowGrammarsHaveSmallQueries(t *testing.T) {
	for language, limit := range map[string]int{"arduino": 60, "crystal": 20} {
		entry := grammarset.DetectLanguageByName(language)
		if entry == nil {
			t.Fatalf("no %s grammar in this build", language)
		}
		if n := strings.Count(definitionQueryText(*entry), "@definition."); n > limit {
			t.Errorf("%s: %d definition patterns, want at most %d", language, n, limit)
		}
	}
}
