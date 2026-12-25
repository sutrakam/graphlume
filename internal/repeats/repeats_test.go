package repeats

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func code(from, n int) string {
	var b strings.Builder
	for i := from; i < from+n; i++ {
		fmt.Fprintf(&b, "\tstep(%d, \"a line of code that is like no other\")\n", i)
	}
	return b.String()
}

var t0 = time.Now().Truncate(time.Second)

func TestFoldLeavesOutOnlyWhatWasShown(t *testing.T) {
	m := New()
	m.Shown(code(0, 100), t0)
	// One line changed in the middle: it is shown, with the lines at the
	// edges of each block, and nothing else.
	edited := strings.Replace(code(0, 100), "step(50,", "leap(50,", 1)
	got, n := m.Fold("cat a.go", edited, t0.Add(time.Minute))
	for _, want := range []string{"step(0,", "step(49,", "leap(50,", "step(51,", "step(99,", "left out 48 lines here", "left out 47 lines here"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing from\n%s", want, got)
		}
	}
	if strings.Contains(got, "step(20,") || n != len(edited)-len(got) || !strings.HasSuffix(got, "\n") {
		t.Errorf("saved %d of %d:\n%s", n, len(edited), got)
	}
	// Asked again, the command is answered whole, and that is a cost.
	if again, n := m.Fold("cat a.go", edited, t0.Add(2*time.Minute)); again != edited || n >= 0 {
		t.Errorf("the second time: %d\n%s", n, again)
	}
}

func TestFoldShowsWhatMightNotBeInFrontOfTheAgent(t *testing.T) {
	text := code(0, 60)
	lines := strings.SplitAfter(strings.TrimSuffix(text, "\n"), "\n")
	var turned strings.Builder
	for i := len(lines) - 1; i >= 0; i-- {
		turned.WriteString(strings.TrimSuffix(lines[i], "\n") + "\n")
	}
	for name, c := range map[string]struct {
		out string
		at  time.Time
	}{
		"other lines":           {code(500, 60), t0},
		"the same, turned over": {turned.String(), t0},
		"too few lines":         {code(0, MinLines-1), t0},
		"too long ago":          {text, t0.Add(MaxAge + time.Minute)},
		"every other line":      {strings.ReplaceAll(text, "\n", "\n-- a line between\n"), t0},
		"nothing":               {"\n\n", t0},
	} {
		m := New()
		m.Shown(text, t0)
		if got, n := m.Fold("x", c.out, c.at); got != c.out || n != 0 {
			t.Errorf("%s: saved %d\n%s", name, n, got)
		}
	}
	// What a note stood for is not taken as shown again: it ages from when it was.
	m := New()
	m.Shown(text, t0)
	_, _ = m.Fold("a", text, t0.Add(20*time.Minute))
	if got, _ := m.Fold("b", text, t0.Add(40*time.Minute)); got != text {
		t.Error("a note was counted as the lines themselves")
	}
}

// A test that fails the same way twice says so both times.
func TestFoldNeverHidesAFailure(t *testing.T) {
	fail := "    pay_test.go:88: --- FAIL: TestPay/refund want 200 got 500\n"
	near := "ValueError: bad value\n"
	text := code(0, 40) + fail + code(40, 40) + near + code(80, 5) + "WARNING: slow\n"
	m := New()
	m.Shown(text, t0)
	got, n := m.Fold("make b", text, t0)
	for _, want := range []string{fail, near, "WARNING: slow", "left out 39 lines here", "step(82,"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing from\n%s", want, got)
		}
	}
	if strings.Contains(got, "step(20,") || strings.Contains(got, "step(60,") || strings.Count(got, fail) != 1 || n != len(text)-len(got) || n <= 0 {
		t.Errorf("saved %d:\n%s", n, got)
	}
}

// Short outputs are not remembered, so where the lines were is not known more
// closely than that they were shown.
func TestFoldDoesNotSayWhichOutput(t *testing.T) {
	m := New()
	_, _ = m.Fold("make one", code(0, 30), t0)
	_, _ = m.Fold("git status", "clean\n", t0)
	got, n := m.Fold("make two", code(0, 30), t0)
	if n <= 0 || strings.Contains(got, "just before") || !strings.Contains(got, "are in an earlier output in this conversation") {
		t.Errorf("saved %d:\n%s", n, got)
	}
}

func TestMemoryIsKeptForEachAgentAndHoldsNoText(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	ctx := context.Background()
	fold := func(who string) (n int) {
		Update(ctx, who, t0, func(m *Memory) bool { _, n = m.Fold("cat "+who, code(0, 60), t0); return true })
		return n
	}
	if fold("a") != 0 || fold("a") <= 0 || fold("a") >= 0 || fold("b") != 0 {
		t.Error("want: shown, left out, shown again when asked; and another agent has a memory of its own")
	}
	p, _ := Path("a")
	b, err := os.ReadFile(p)
	if err != nil || strings.Contains(string(b), "step") {
		t.Fatalf("%v", err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("others can read it: %v", fi.Mode())
	}
	Forget("a")
	if fold("a") != 0 {
		t.Error("a compaction did not clear the memory")
	}
}

func FuzzDecode(f *testing.F) {
	m := New()
	m.Shown(code(0, 30), t0)
	_, _ = m.Fold("x", code(0, 30), t0)
	f.Add(m.encode(t0))
	f.Fuzz(func(t *testing.T, b []byte) {
		if m, err := decode(b); err == nil {
			_, _ = m.Fold("x", code(0, 30), t0)
		}
	})
}

// FuzzFold: without its notes, an answer is made of the text's own lines, in order.
func FuzzFold(f *testing.F) {
	f.Add(code(0, 40), code(10, 60))
	f.Fuzz(func(t *testing.T, had, text string) {
		m := New()
		m.Shown(had, t0)
		got, _ := m.Fold("x", text, t0)
		rest := strings.Split(text, "\n")
		for _, l := range strings.Split(got, "\n") {
			if strings.HasPrefix(l, "[GraphLume left out ") {
				continue
			}
			for len(rest) > 0 && rest[0] != l {
				rest = rest[1:]
			}
			if len(rest) == 0 {
				t.Fatalf("%q is not in the text, or out of order", l)
			}
			rest = rest[1:]
		}
	})
}
