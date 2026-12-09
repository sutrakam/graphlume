package globmatch

import (
	"strings"
	"testing"
	"time"
)

func TestPath(t *testing.T) {
	cases := []struct {
		pat, p string
		want   bool
	}{
		{"packages/*", "packages/a", true},
		{"packages/*", "packages/a/b", false},
		{"packages/**", "packages", true},
		{"packages/**", "packages/a/b", true},
		{"**", ".", true},
		{"**", "a/b/c", true},
		{"**/x", "x", true},
		{"**/x", "a/b/x", true},
		{"**/x", "a/b/y", false},
		{"a/**/b/**/c", "a/b/c", true},
		{"a/**/b/**/c", "a/q/b/r/s/c", true},
		{"a/**/b/**/c", "a/q/r/s/c", false},
		{"a/**/**/**/b", "a/b", true},
		{"apps/[ab]*", "apps/beta", true},
		{"apps/[", "apps/[", false}, // a malformed segment never matches
		{"./apps/*", "apps/web", true},
		{"apps//*", "apps/web", true},
	}
	for _, c := range cases {
		if got := Path(c.pat, c.p); got != c.want {
			t.Errorf("Path(%q, %q) = %v, want %v", c.pat, c.p, got, c.want)
		}
	}
}

func TestSplitCollapsesDoubleStar(t *testing.T) {
	got := Split("./a/**/**//**/b/**")
	if strings.Join(got, "|") != "a|**|b|**" {
		t.Fatalf("Split = %q", got)
	}
}

// TestMatchLinearTime: forty "**" segments (adjacent, and each separated by a
// wildcard so collapsing cannot help) against forty path segments, with the
// match failing only at the end, which is the worst case for a backtracking
// matcher.
func TestMatchLinearTime(t *testing.T) {
	parts := strings.Split(strings.Repeat("a/", 40)+"a", "/")
	pats := []string{
		strings.Repeat("**/", 40) + "zz",
		strings.Repeat("**/a*/", 40) + "zz",
		strings.Repeat("**/*/", 40) + "zz",
	}
	for _, pat := range pats {
		done := make(chan time.Duration, 1)
		go func() {
			start := time.Now()
			for i := 0; i < 100; i++ {
				if Path(pat, strings.Join(parts, "/")) {
					t.Errorf("Path(%q) matched", pat)
				}
			}
			done <- time.Since(start)
		}()
		select {
		case d := <-done:
			if d > 50*time.Millisecond {
				t.Errorf("100 matches of %q took %v, want under 50ms", pat, d)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("matching %q did not finish in 5s", pat)
		}
	}
}

type comp struct {
	s   string
	any bool
}

func TestMatchGenericSegments(t *testing.T) {
	ds := func(c comp) bool { return c.any }
	one := func(c comp, part string) bool { return c.s == part }
	pats := []comp{{s: "a"}, {any: true}, {any: true}, {s: "b"}}
	if !Match(pats, []string{"a", "x", "y", "b"}, ds, one) {
		t.Error("a/**/**/b should match a/x/y/b")
	}
	if Match(pats, []string{"a", "x", "y"}, ds, one) {
		t.Error("a/**/**/b should not match a/x/y")
	}
	if Match([]comp{}, []string{"a"}, ds, one) {
		t.Error("an empty pattern should not match a path")
	}
	long := make([]string, 300)
	for i := range long {
		long[i] = "a"
	}
	if !Match([]comp{{any: true}, {s: "a"}}, long, ds, one) {
		t.Error("**/a should match a 300-segment path")
	}
}
