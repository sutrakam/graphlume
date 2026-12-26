package sqltext

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestBlankPsql(t *testing.T) {
	for name, c := range map[string]struct{ src, want string }{
		"none":             {"SELECT 1;\n", "SELECT 1;\n"},
		"a command":        {"\\echo it's\nCREATE TABLE a (b int);", "          \nCREATE TABLE a (b int);"},
		"indented":         {"  \\if :x\nSELECT 1;", "        \nSELECT 1;"},
		"sends":            {"SELECT 'x' \\gexec\nSELECT 2;", "SELECT 'x' ;     \nSELECT 2;"},
		"in a string":      {"SELECT 'a\n\\echo b';", "SELECT 'a\n\\echo b';"},
		"in a body":        {"AS $f$\n\\d x\n$f$;", "AS $f$\n\\d x\n$f$;"},
		"in a comment":     {"-- \\d x\n/*\n\\d\n*/ SELECT 1;", "-- \\d x\n/*\n\\d\n*/ SELECT 1;"},
		"rows":             {"COPY t (a) FROM stdin;\n1\tit's\n\\.\nSELECT 1;", "COPY t (a) FROM stdin;\n      \n  \nSELECT 1;"},
		"rows with no end": {"COPY t FROM stdin;\n1\n\\d\n", "COPY t FROM stdin;\n1\n  \n"},
		"CRLF":             {"\\set x 1\r\nSELECT 1;", "        \r\nSELECT 1;"},
	} {
		src := []byte(c.src)
		if got := string(BlankPsql(src)); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
		if string(src) != c.src {
			t.Errorf("%s: the source was changed", name)
		}
	}
}

// The reader is linear: none of these makes it search the file again and again.
func TestBlankPsqlIsLinear(t *testing.T) {
	for name, unit := range map[string]string{
		"open dollar tags":   "$a%d$ \\x\n",
		"copies with no end": "COPY t FROM stdin;\n",
		"commands":           "\\echo a\n",
		"backslashes":        "\\",
	} {
		src := bytes.Repeat([]byte(strings.ReplaceAll(unit, "%d", "")), 2<<20/len(unit))
		began := time.Now()
		BlankPsql(src)
		if took := time.Since(began); took > 2*time.Second {
			t.Errorf("%s: %v for %d bytes", name, took, len(src))
		}
	}
}
