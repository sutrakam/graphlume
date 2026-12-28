package registry

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

func occurrenceLines(text, name, lang string) []int {
	var out []int
	for _, o := range codeOccurrences(&pacer{ctx: context.Background()}, text, name, lang) {
		out = append(out, o.line)
	}
	return out
}

// An occurrence in a comment or in the text of a string is prose; one in an
// interpolation is code. What cannot be told is read as code.
func TestCodeOccurrencesReadCodeAndNotProse(t *testing.T) {
	for _, tc := range []struct {
		why, lang, text string
		want            []int
	}{
		{"trailing and block comments", "go", "x := 1 // limit\n/* limit\nlimit */\ny := limit\n", []int{4}},
		{"strings", "go", "a(\"limit\")\nb(`\nlimit\n`)\nc(limit)\n", []int{5}},
		{"a template in a Go string", "go", "t := `{{if .limit}}limit{{end}}`\n", []int{1}},
		{"two on a line", "go", "if limit > 0 { limit = 2 }\n", []int{1, 1}},
		{"longer names", "go", "limits := maxlimit + limit_2 + limit\n", []int{1}},
		{"a prefix decrement is no comment", "java", "--limit;\n", []int{1}},
		{"f-string and docstring", "python", "\"\"\"limit\nlimit\"\"\"\nprint(f\"{self.limit}\")\n# limit\nx = limit  # limit\n", []int{3, 5}},
		{"template literal", "typescript", "`${o.limit} limit`\n", []int{1}},
		{"an apostrophe in JSX text", "tsx", "<p>don't</p>{limit}\n", []int{1}},
		{"a lifetime", "rust", "fn f<'a>(x: &'a T) -> u8 { limit }\n", []int{1}},
		{"a char", "java", "if (c == '\"') limit = '\\'';\n", []int{1}},
		{"a PHP local and a property", "php", "$limit = 1;\n$this->limit = self::$limit;\n", []int{2, 2}},
		{"Kotlin interpolation", "kotlin", "println(\"$limit\")\n", []int{1}},
		{"JSON in a Java string", "java", "a(\"{\\\"limit\\\": 1}\");\n", nil},
		{"braces in a plain script string", "typescript", "a('{limit}')\n", nil},
		{"Swift interpolation", "swift", "print(\"\\(limit) limit\")\n", []int{1}},
		{"PHP interpolation", "php", "echo \"$this->limit limit\";\n", []int{1}},
		{"an unclosed quote hides nothing", "java", "say(\"oops, limit);\n", []int{1}},
	} {
		if got := occurrenceLines(tc.text, "limit", tc.lang); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s (%s): lines %v, want %v in %q", tc.why, tc.lang, got, tc.want, tc.text)
		}
	}
}

func fieldSym(name, fqn string, line int) symSpec {
	return symSpec{name: name, fqn: fqn, kind: model.KindField, line: line}
}

// TestUnrecordedUsesOfAGoField: a field is used through a selector or as a key
// of a literal. A local of its name, a comment, a string and the field of the
// name another struct declares are not uses of it.
func TestUnrecordedUsesOfAGoField(t *testing.T) {
	r, run := seedTextFiles(t, []fileSpec{{path: "a.go", lang: "go", hash: "a1", content: strings.Join([]string{
		"package p",
		"type C struct { Dist int }",
		"type D struct { Dist int }",
		"func a(c C) int { if c.Dist <= 0 { return 1 }; return 2 }",
		"func b() C { return C{Dist: 1} }",
		"func c() int { Dist := 3; return Dist }",
		"var s = \"c.Dist\" // c.Dist",
		"func d(c C) int { return c.",
		"\tDist }",
		"",
	}, "\n"), syms: []symSpec{fieldSym("Dist", "C.Dist", 2), fieldSym("Dist", "D.Dist", 3)}}})
	defs := []DefSpan{{Path: "a.go", From: 2, To: 2}, {Path: "a.go", From: 3, To: 3}}
	got, err := r.UnrecordedUses(context.Background(), run, "Dist", "field", "go", defs)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Place{{"a.go", 4}, {"a.go", 5}, {"a.go", 9}}; !got.Known || !got.Complete || !reflect.DeepEqual(got.Sample, want) {
		t.Errorf("UnrecordedUses = %+v, want %v", got, want)
	}
}

// `os.Args` is a name of a package and never a field, whichever way the file
// names the package.
func TestAGoFieldIsNotAPackagesName(t *testing.T) {
	text := "package p\n\nimport \"x/os\"\nimport geo \"y/z\"\n\ntype C struct { Dist int }\n\nfunc e(c C) int {\n\treturn os.Dist +\n\t\tgeo.Dist +\n\t\tc.os.Dist +\n\t\tz.Dist\n}\n"
	got, _, _ := unrecordedLines(context.Background(), text, "Dist", "field", "go", "a.go", []DefSpan{{Path: "a.go", From: 6, To: 6}}, nil, false)
	if want := []int{11, 12}; !reflect.DeepEqual(got, want) {
		t.Errorf("lines %v, want %v", got, want)
	}
}

// A line is accounted for when the index recorded as many uses on it as the
// text has, or when a compiler read it.
func TestUnrecordedUsesCountsTheUsesOnALine(t *testing.T) {
	r, f := newAnswersFixture(t)
	ctx := context.Background()
	text := strings.Join([]string{
		"package p",
		"type C struct { Dist int }",
		"func a(c *C) { if c.Dist <= 0 { c.Dist = 2 } }", // one of two recorded
		"func b(c *C) { c.Dist = 2 }",                    // recorded
		"func e(c *C) { if c.Dist <= 0 { c.Dist = 2 } }", // read by the compiler
		"",
	}, "\n")
	field := f.sym("a.go", "go", "Dist", "field", 2, 2, 0)
	fn := f.sym("a.go", "go", "a", "function", 3, 5, 0)
	f.ref("a.go", "go", "Dist", "c", 3, ResolutionResolved, field)
	f.ref("a.go", "go", "Dist", "c", 4, ResolutionResolved, field)
	f.exec(`INSERT INTO edges_v (index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, source)
	        VALUES (?,?,?,'WRITES','exact','a.go',5,'compiler')`, f.run, fn, field)

	recorded, ok, err := r.recordedUses(ctx, f.run, "Dist", false)
	if err != nil || !ok {
		t.Fatalf("recordedUses: ok %v err %v", ok, err)
	}
	got, sameLine, _ := unrecordedLines(context.Background(), text, "Dist", "field", "go", "a.go", []DefSpan{{Path: "a.go", From: 2, To: 2}}, recorded, false)
	if want := []int{3}; !reflect.DeepEqual(got, want) || sameLine != 1 {
		t.Errorf("unrecorded lines %v and %d on a listed line, want %v and 1", got, sameLine, want)
	}
}

// The receiver of a method is part of the method's declaration; the type in
// its parameters is a use. An import and a closing tag are not uses.
func TestUnrecordedUsesOfAType(t *testing.T) {
	line := func(text, name, kind, lang string, from int) []int {
		lines, _, _ := unrecordedLines(context.Background(), text, name, kind, lang, "f", []DefSpan{{Path: "f", From: from, To: from}}, nil, false)
		return lines
	}
	if got := line("package p\ntype C struct{}\nfunc (c *C) A() {}\nfunc (c *C) B(o C) {}\nvar x = C{}\n", "C", "class", "go", 2); !reflect.DeepEqual(got, []int{4, 5}) {
		t.Errorf("go: %v", got)
	}
	if got := line("import { C } from './c'\nexport class C {}\nconst y = <C>\n</C>\nnew C()\n", "C", "class", "tsx", 2); !reflect.DeepEqual(got, []int{3, 5}) {
		t.Errorf("tsx: %v", got)
	}
}

// An assignment is told from a read, a comparison, a declaration, a keyword
// argument and an assignment to an element.
func TestIsWriteTellsAnAssignment(t *testing.T) {
	for _, tc := range []struct {
		lang, kind, line string
		want             bool
	}{
		{"python", "field", "self.limit = 3", true},
		{"python", "field", "self.limit += 3", true},
		{"python", "field", "self.limit //= 3", true},
		{"python", "field", "limit = 3", false},
		{"python", "field", "if self.limit == 3:", false},
		{"python", "field", "x = self.limit", false},
		{"python", "field", "self.limit[0] = 1", false},
		{"python", "variable", "limit = 3", true},
		{"python", "variable", "page(limit=3)", false},
		{"python", "variable", "    limit=3,", false},
		{"java", "field", "limit = 3;", true},
		{"java", "field", "if (x) limit = 3;", true},
		{"java", "field", "int limit = 3;", false},
		{"java", "field", "this.limit <<= 1;", true},
		{"java", "field", "if (this.limit <= 1) {", false},
		{"java", "field", "if (this.limit >= 1) {", false},
		{"java", "field", "this.limit++;", true},
		{"go", "field", "c.limit = 3", true},
		{"go", "field", "C{limit: 3}", false},
		{"go", "variable", "limit := 3", false},
		{"typescript", "variable", "const f = limit => 3", false},
		{"typescript", "field", "this.limit ??= 3", true},
		{"php", "field", "$this->limit = 3;", true},
		{"ruby", "field", "@limit = 3", true},
		{"lua", "variable", "x = limit -- note", false},
	} {
		at := strings.Index(tc.line, "limit")
		if got := isWrite(tc.line, "limit", tc.kind, tc.lang, at); got != tc.want {
			t.Errorf("%s %s %q: write = %v, want %v", tc.lang, tc.kind, tc.line, got, tc.want)
		}
	}
}
