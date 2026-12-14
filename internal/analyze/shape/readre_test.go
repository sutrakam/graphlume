package shape

import (
	"fmt"
	"regexp"
	"testing"
)

// TestReadReIsThePatternItReplaces: the cached pattern is the one Reads
// compiled per variable, so Reads returns what it returned.
func TestReadReIsThePatternItReplaces(t *testing.T) {
	for _, v := range []string{"res", "data", "a$b", "r2"} {
		want := `\b` + regexp.QuoteMeta(v) + `(?:\?)?\.(\w+)|\b` + regexp.QuoteMeta(v) + `\[["'](\w+)["']\]`
		re := readRe(v)
		if re.String() != want {
			t.Errorf("readRe(%q) = %q, want %q", v, re.String(), want)
		}
		if readRe(v) != re {
			t.Errorf("readRe(%q) compiled the pattern twice", v)
		}
	}
}

// TestReadReCacheIsBounded: a repository of unusual names cannot grow the
// cache past readReCap; a name past the bound is still answered.
func TestReadReCacheIsBounded(t *testing.T) {
	for i := 0; i < readReCap+50; i++ {
		if readRe(fmt.Sprintf("bound%d", i)) == nil {
			t.Fatal("nil pattern")
		}
	}
	readReMu.Lock()
	n := len(readRes)
	readReMu.Unlock()
	if n > readReCap {
		t.Errorf("cache holds %d patterns, bound is %d", n, readReCap)
	}
}
