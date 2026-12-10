package guards

import (
	"reflect"
	"strings"
	"testing"
)

// lineOf returns the 1-based line of the first line containing marker.
func lineOf(t *testing.T, src, marker string) int {
	t.Helper()
	for i, l := range strings.Split(src, "\n") {
		if strings.Contains(l, marker) {
			return i + 1
		}
	}
	t.Fatalf("marker %q not in source", marker)
	return 0
}

func colOf(src, marker string) int {
	for _, l := range strings.Split(src, "\n") {
		if i := strings.Index(l, marker); i >= 0 {
			return i + 1
		}
	}
	return 0
}

type guardCase struct {
	name, lang, src, marker string
	want                    []string
}

func run(t *testing.T, cases []guardCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Labels(c.lang, []byte(c.src), lineOf(t, c.src, c.marker), colOf(c.src, c.marker))
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("labels = %q, want %q", got, c.want)
			}
		})
	}
}

func TestGuardLabelIfElse(t *testing.T) {
	run(t, []guardCase{
		{"go if", "go", `package p

func f(x int, err error) {
	if x > 0 {
		pos() // MARK
	} else if x < 0 {
		neg() // MARK2
	} else {
		zero() // MARK3
	}
}
`, "pos()", []string{"x > 0"}},
		{"go else-if", "go", `package p

func f(x int) {
	if x > 0 {
		pos()
	} else if x < 0 {
		neg()
	} else {
		zero()
	}
}
`, "neg()", []string{"not (x > 0)", "x < 0"}},
		{"go else", "go", `package p

func f(x int) {
	if x > 0 {
		pos()
	} else if x < 0 {
		neg()
	} else {
		zero()
	}
}
`, "zero()", []string{"not (x > 0)", "not (x < 0)"}},
		{"go nested with init", "go", `package p

func f(m map[string]int) {
	if v, ok := m["a"]; ok {
		for _, i := range m {
			if v > i {
				hit()
			}
		}
	}
}
`, "hit()", []string{"ok", "v > i"}},
		{"go switch", "go", `package p

func f(k int) {
	switch k {
	case 1:
		one()
	case 2, 3:
		many()
	default:
		other()
	}
}
`, "many()", []string{"k in (2, 3)"}},
		{"ts if else", "typescript", `function f(x: number) {
  if (x > 0) {
    pos();
  } else {
    notPos();
  }
}
`, "notPos()", []string{"not (x > 0)"}},
		{"ts ternary true and false", "typescript", `function f(a: boolean) {
  const x = a ? yes() : no();
}
`, "no()", []string{"not (a)"}},
		{"ts ternary true", "typescript", `function f(a: boolean) {
  const x = a ? yes() : no();
}
`, "yes()", []string{"a"}},
		{"ts and", "typescript", `function f(a: boolean, b: boolean) {
  a && b && run();
}
`, "run()", []string{"a", "b"}},
		{"ts catch", "typescript", `function f() {
  try {
    ok();
  } catch (e) {
    recover();
  }
}
`, "recover()", []string{"an error is caught (e)"}},
		{"ts switch", "typescript", `function f(k: string) {
  switch (k) {
    case 'a':
      doA();
      break;
    default:
      other();
  }
}
`, "other()", []string{"default case of k"}},
		{"ts arrow stops climbing", "typescript", `if (outer) {
  items.forEach((i) => {
    if (i.ok) {
      go();
    }
  });
}
`, "go()", []string{"i.ok"}},
		{"python if elif else", "python", `def f(x):
    if x > 0:
        pos()
    elif x < 0:
        neg()
    else:
        zero()
`, "neg()", []string{"not (x > 0)", "x < 0"}},
		{"python else", "python", `def f(x):
    if x > 0:
        pos()
    else:
        zero()
`, "zero()", []string{"not (x > 0)"}},
		{"python except nested", "python", `def f(x):
    try:
        a()
    except ValueError as e:
        if x:
            fix()
`, "fix()", []string{"an error is raised (ValueError as e)", "x"}},
		{"python ternary", "python", `def f(a):
    y = yes() if a else no()
`, "no()", []string{"not (a)"}},
		{"python and", "python", `def f(a, b):
    a and b and run()
`, "run()", []string{"a", "b"}},
		{"unconditional", "go", `package p

func f() {
	work()
}
`, "work()", nil},
	})
}

func TestGuardLabelEarlyReturn(t *testing.T) {
	run(t, []guardCase{
		{"go block form", "go", `package p

func f(x int, err error) error {
	if err != nil {
		return err
	}
	if x == 0 {
		return nil
	}
	work()
	return nil
}
`, "work()", []string{"not (err != nil)", "not (x == 0)"}},
		{"go exit after the site is not a guard", "go", `package p

func f(x int) {
	work()
	if x == 0 {
		return
	}
}
`, "work()", nil},
		{"go if with else is not an early exit", "go", `package p

func f(x int) {
	if x == 0 {
		return
	} else {
		other()
	}
	work()
}
`, "work()", nil},
		{"go early exit then nested if", "go", `package p

func f(a, b bool) {
	if !a {
		return
	}
	if b {
		work()
	}
}
`, "work()", []string{"not (!a)", "b"}},
		{"go closure does not inherit outer exits", "go", `package p

func f(a bool) {
	if a {
		return
	}
	go func() {
		work()
	}()
}
`, "work()", nil},
		{"ts one-line form", "typescript", `function f(x: number | null) {
  if (x === null) return;
  work();
}
`, "work()", []string{"not (x === null)"}},
		{"ts block form with throw", "typescript", `function f(x: number) {
  if (x < 0) {
    throw new Error("neg");
  }
  work();
}
`, "work()", []string{"not (x < 0)"}},
		{"ts string with braces ignored", "typescript", `function f(x: number) {
  const s = "if (nope) {";
  work();
}
`, "work()", nil},
		{"python one-line", "python", `def f(x):
    if x is None: return
    work()
`, "work()", []string{"not (x is None)"}},
		{"python block raise", "python", `def f(x, y):
    if x < 0:
        log()
        raise ValueError(x)
    if y:
        work()
`, "work()", []string{"not (x < 0)", "y"}},
		{"python continue in loop", "python", `def f(items):
    for i in items:
        if not i.ok:
            continue
        work()
`, "work()", []string{"not (not i.ok)"}},
		{"python exit with else is not early", "python", `def f(x):
    if x:
        return 1
    else:
        y = 2
    work()
`, "work()", nil},
	})
}

func TestGuardCacheParsesOncePerFile(t *testing.T) {
	src := []byte("function f(a) {\n  if (a) {\n    one();\n    two();\n  }\n}\n")
	c := NewCache(4)
	for line := 3; line <= 4; line++ {
		if got := c.Labels("a.ts", "typescript", src, line, 0); !reflect.DeepEqual(got, []string{"a"}) {
			t.Fatalf("line %d labels = %q", line, got)
		}
	}
	if c.Parses() != 1 {
		t.Fatalf("parses = %d, want 1", c.Parses())
	}
	c.Labels("a.ts", "typescript", append(src, '\n'), 3, 0)
	if c.Parses() != 2 {
		t.Fatalf("changed content must re-parse; parses = %d", c.Parses())
	}
}

func TestGuardFormat(t *testing.T) {
	if got := Format([]string{"a", "not (b)"}); got != "a and not (b)" {
		t.Fatalf("Format = %q", got)
	}
}
