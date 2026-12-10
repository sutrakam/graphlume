package slice

import (
	"strings"
	"testing"
)

func filler(n int) string {
	return strings.Repeat("\tstep := compute(value)\n", n)
}

func TestCondenseKeepsControlFlow(t *testing.T) {
	cases := map[string]struct {
		lang, src string
		want      []string
	}{
		"go": {"go", "func run(x int) error {\n" + filler(6) + "\tif x > 3 {\n\t\treturn errors.New(\"big\")\n\t}\n" + filler(6) + "\tres, err := f()\n\tif err != nil {\n\t\treturn err\n\t}\n" + filler(5) + "}",
			[]string{"func run(x int) error {", "if x > 3 {", "return errors.New(\"big\")", "if err != nil {", "return err", "}"}},
		"typescript": {"typescript", "function run(x: number) {\n" + filler(6) + "  if (x > 3) {\n    throw new Error('big');\n  }\n" + filler(6) + "  } else {\n    return 1;\n  }\n" + filler(5) + "}",
			[]string{"function run(x: number) {", "if (x > 3) {", "throw new Error('big');", "} else {", "return 1;", "}"}},
		"python": {"python", "def run(x):\n" + filler(6) + "    if x > 3:\n        raise ValueError('big')\n" + filler(6) + "    try:\n        return g()\n    except KeyError:\n        return None\n" + filler(5) + "    pass",
			[]string{"def run(x):", "if x > 3:", "raise ValueError('big')", "try:", "return g()", "except KeyError:"}},
	}
	for name, c := range cases {
		got := Condense(c.src, 10, c.lang, 100)
		if !strings.Contains(got, "omitted") {
			t.Fatalf("%s: nothing condensed:\n%s", name, got)
		}
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: lost %q in:\n%s", name, w, got)
			}
		}
	}
}

func TestCondenseMarkerLineRangeExact(t *testing.T) {
	src := "func a() {\n" + filler(5) + "\treturn 1\n}"
	got := Condense(src, 20, "go", 10)
	want := "func a() {\n… lines 21-25 omitted\n\treturn 1\n}"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestNoCondenseWhenBodyFits(t *testing.T) {
	src := "func a() {\n" + filler(8) + "}"
	if got := Condense(src, 1, "go", len(src)); got != src {
		t.Fatalf("changed a body that fits:\n%s", got)
	}
}

func TestCondenseDeterministic(t *testing.T) {
	src := "func a() {\n" + filler(9) + "\tif x {\n\t\treturn\n\t}\n" + filler(5) + "}"
	first := Condense(src, 3, "go", 50)
	for i := 0; i < 5; i++ {
		if Condense(src, 3, "go", 50) != first {
			t.Fatal("output differs between runs")
		}
	}
}
