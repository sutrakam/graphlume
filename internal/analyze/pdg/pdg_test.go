package pdg

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func analyze(t *testing.T, lang, src string) *File {
	t.Helper()
	f, err := Analyze(context.Background(), lang, []byte(src), Options{})
	if err != nil {
		t.Fatalf("%s: %v", lang, err)
	}
	if f == nil {
		t.Fatalf("%s: no result", lang)
	}
	return f
}

func gateLines(gs []Gate) string {
	var parts []string
	for _, g := range gs {
		parts = append(parts, fmt.Sprintf("%d:%s", g.Line, g.Branch))
	}
	return strings.Join(parts, ",")
}

// TestGatesFindsGuardingIf: the statement inside an if is gated by that if's
// true branch, and the statement after an if whose true branch returns is
// gated by its false branch, in each of the four languages.
func TestGatesFindsGuardingIf(t *testing.T) {
	cases := []struct {
		lang, src         string
		guarded, after    int
		wantIn, wantAfter string
	}{
		{"go", "package p\n\nfunc handle(r *Req) error {\n\tif r.User == nil {\n\t\treturn errNoUser\n\t}\n\tif r.Admin {\n\t\tdeleteAll(r)\n\t}\n\tlog(r)\n\treturn nil\n}\n",
			8, 10, "7:true,4:false", "4:false"},
		{"python", "def handle(r):\n    if r.user is None:\n        return None\n    if r.admin:\n        delete_all(r)\n    log(r)\n",
			5, 6, "4:true,2:false", "2:false"},
		{"typescript", "function handle(r: Req) {\n  if (r.user == null) {\n    return;\n  }\n  if (r.admin) {\n    deleteAll(r);\n  }\n  log(r);\n}\n",
			6, 8, "5:true,2:false", "2:false"},
		{"java", "class H {\n  void handle(Req r) {\n    if (r.user == null) {\n      return;\n    }\n    if (r.admin) {\n      deleteAll(r);\n    }\n    log(r);\n  }\n}\n",
			7, 9, "6:true,3:false", "3:false"},
	}
	for _, c := range cases {
		f := analyze(t, c.lang, c.src)
		fn := f.FuncAt(c.guarded)
		if fn == nil || fn.Name != "handle" {
			t.Fatalf("%s: function at line %d = %+v, want handle", c.lang, c.guarded, fn)
		}
		if got := gateLines(fn.Gates(c.guarded)); got != c.wantIn {
			t.Errorf("%s: gates of line %d = %q, want %q", c.lang, c.guarded, got, c.wantIn)
		}
		if got := gateLines(fn.Gates(c.after)); got != c.wantAfter {
			t.Errorf("%s: gates of line %d = %q, want %q", c.lang, c.after, got, c.wantAfter)
		}
	}
}

func defLines(ds []Def) string {
	var parts []string
	for _, d := range ds {
		parts = append(parts, fmt.Sprintf("%s@%d", d.Var, d.Line))
	}
	return strings.Join(parts, ",")
}

// TestReachingDefs: the definitions of a variable that reach a use are the
// ones on some path to it with no redefinition in between, parameters
// included, and a loop carries its own definition back to its head.
func TestReachingDefs(t *testing.T) {
	goSrc := "package p\n\nfunc f(a int) int {\n\tx := 1\n\tif a > 0 {\n\t\tx = 2\n\t}\n\ty := x + a\n\tx = 3\n\treturn x + y\n}\n"
	fn := analyze(t, "go", goSrc).FuncAt(8)
	if got := defLines(fn.ReachingDefs(8, "x")); got != "x@4,x@6" {
		t.Errorf("x at line 8 = %q, want x@4,x@6", got)
	}
	if got := defLines(fn.ReachingDefs(8, "a")); got != "a@3" {
		t.Errorf("a at line 8 = %q, want the parameter a@3", got)
	}
	if got := defLines(fn.ReachingDefs(10, "")); got != "x@9,y@8" {
		t.Errorf("all uses at line 10 = %q, want x@9,y@8", got)
	}

	pySrc := "def g(n):\n    s = 0\n    for i in range(n):\n        s = s + i\n    return s\n"
	py := analyze(t, "python", pySrc).FuncAt(4)
	if got := defLines(py.ReachingDefs(4, "s")); got != "s@2,s@4" {
		t.Errorf("python s at line 4 = %q, want s@2,s@4", got)
	}
	if got := defLines(py.ReachingDefs(5, "s")); got != "s@2,s@4" {
		t.Errorf("python s at line 5 = %q, want s@2,s@4", got)
	}
	if got := defLines(py.ReachingDefs(4, "i")); got != "i@3" {
		t.Errorf("python i at line 4 = %q, want the loop variable i@3", got)
	}
}

// TestPDGBudgetSkipsWhole: a function past the per-function budget (a
// generated 10,000-case switch) is marked skipped with no graph at all, never
// a partial one, and the small function beside it is still analysed.
func TestPDGBudgetSkipsWhole(t *testing.T) {
	var b strings.Builder
	b.WriteString("package p\n\nfunc small(a int) int {\n\tif a > 0 {\n\t\treturn 1\n\t}\n\treturn 0\n}\n\nfunc huge(x int) int {\n\tswitch x {\n")
	for i := 0; i < 10000; i++ {
		fmt.Fprintf(&b, "\tcase %d:\n\t\treturn %d\n", i, i*2)
	}
	b.WriteString("\t}\n\treturn -1\n}\n")
	f := analyze(t, "go", b.String())
	if len(f.Funcs) != 2 {
		t.Fatalf("functions = %d, want 2", len(f.Funcs))
	}
	huge := f.FuncAt(12)
	if huge == nil || huge.Name != "huge" {
		t.Fatalf("function at line 12 = %+v, want huge", huge)
	}
	if !huge.Skipped || huge.SkipReason == "" {
		t.Fatalf("huge: skipped = %v (%q), want skipped with a reason", huge.Skipped, huge.SkipReason)
	}
	if len(huge.Nodes) != 0 || huge.Gates(12) != nil || huge.ReachingDefs(12, "") != nil {
		t.Fatalf("huge: a skipped function holds %d nodes; want none and no answers", len(huge.Nodes))
	}
	small := f.FuncAt(5)
	if small == nil || small.Skipped || gateLines(small.Gates(5)) != "4:true" {
		t.Fatalf("small: %+v, want analysed with its gate", small)
	}
	if f.Skipped() != 1 {
		t.Fatalf("skipped count = %d, want 1", f.Skipped())
	}
}

// TestRecordRoundTrip: the record index --pdg leaves is read back as written.
func TestRecordRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if _, ok := Load(dir); ok {
		t.Fatal("a missing record loaded")
	}
	want := Record{Run: 7, Files: 3, Functions: 10, Skipped: 1, DurationMS: 4,
		SkippedAt: []Skip{{File: "a.go", Func: "huge", Line: 10}}}
	if err := Save(dir, want); err != nil {
		t.Fatal(err)
	}
	got, ok := Load(dir)
	if !ok || got.Run != 7 || got.Functions != 10 || len(got.SkippedAt) != 1 || got.SkippedAt[0].Func != "huge" {
		t.Fatalf("loaded %+v, %v", got, ok)
	}
}

// TestStatementForms: loops, switches, try and do-while build in each
// language, and a case body is gated by its case.
func TestStatementForms(t *testing.T) {
	cases := []struct {
		lang, src string
		line      int
		want      string
	}{
		{"go", "package p\n\nfunc f(x int, m map[int]int) int {\n\tfor k, v := range m {\n\t\t_ = k + v\n\t}\n\tfor {\n\t\tbreak\n\t}\n\tswitch x {\n\tcase 1:\n\t\tfallthrough\n\tcase 2:\n\t\tx = 2\n\tdefault:\n\t}\n\treturn x\n}\n",
			14, "10:case 1,10:case 2"},
		{"typescript", "function f(x: number) {\n  do { x++; } while (x < 3);\n  switch (x) {\n    case 1:\n      x = 1;\n      break;\n    default:\n      x = 2;\n  }\n  try { g(); } catch (e) { throw e; } finally { h(); }\n  return x;\n}\n",
			5, "3:case 1"},
		{"java", "class C {\n  int f(int x) {\n    for (int i = 0; i < 3; i++) {\n      x += i;\n    }\n    switch (x) {\n      case 1: x = 1; break;\n      default: x = 2;\n    }\n    try { g(); } catch (Exception e) { throw e; } finally { h(); }\n    return x;\n  }\n}\n",
			4, "3:true"},
		{"python", "def f(x):\n    while x:\n        x = x - 1\n    try:\n        g()\n    except E as e:\n        raise\n    finally:\n        h()\n    with o as w:\n        q = w.a\n    return q\n",
			3, "2:true"},
	}
	for _, c := range cases {
		f := analyze(t, c.lang, c.src)
		if f.Skipped() != 0 || len(f.Funcs) != 1 {
			t.Fatalf("%s: %d functions, %d skipped", c.lang, len(f.Funcs), f.Skipped())
		}
		if got := gateLines(f.FuncAt(c.line).Gates(c.line)); got != c.want {
			t.Errorf("%s: gates of line %d = %q, want %q", c.lang, c.line, got, c.want)
		}
	}
}
