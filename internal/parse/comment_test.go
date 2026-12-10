package parse

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func longComment(nl string, lines int) string {
	return "def a():" + nl + "    return 1" + nl +
		strings.Repeat("# a long comment line of prose, again and again"+nl, lines) +
		"def b():" + nl + "    return 2" + nl
}

func TestLongCommentRunParsesFast(t *testing.T) {
	start := time.Now()
	res := parse(t, "a.py", longComment("\n", 8000))
	took := time.Since(start)
	if took > 3*time.Second*probeScale {
		t.Errorf("took %s, want under 3s", took)
	}
	if res.Status != StatusOK {
		t.Errorf("status %v (%v), want ok", res.Status, res.Err)
	}
	if got := strings.Join(symbolNames(res), ","); got != "a,b" {
		t.Errorf("symbols = %q, want a,b", got)
	}
}

func TestBlankingKeepsCoordinates(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		src := []byte(longComment(nl, 300))
		out, ok := blankCommentRuns(src)
		if !ok {
			t.Fatalf("nl=%q: run of 300 lines not blanked", nl)
		}
		if len(out) != len(src) {
			t.Fatalf("nl=%q: length %d, want %d", nl, len(out), len(src))
		}
		for i := range src {
			if (src[i] == '\n' || src[i] == '\r') && out[i] != src[i] {
				t.Fatalf("nl=%q: line break moved at %d", nl, i)
			}
		}
		if !bytes.HasPrefix(out, []byte("def a():"+nl+"    return 1"+nl)) || !bytes.HasSuffix(out, []byte("def b():"+nl+"    return 2"+nl)) {
			t.Fatalf("nl=%q: code changed", nl)
		}
		if bytes.Contains(out, []byte("#")) {
			t.Fatalf("nl=%q: comment text left", nl)
		}
	}
	short := []byte(longComment("\n", 255))
	if _, ok := blankCommentRuns(short); ok {
		t.Error("a run of 255 lines must be left alone")
	}
}

func TestBlankingFallsBackInsideString(t *testing.T) {
	src := []byte("x = '''\n" + strings.Repeat("# not a comment, a string line\n", 300) + "'''\n")
	if _, ok := blankCommentRuns(src); ok {
		t.Error("a run inside a triple-quoted string was blanked")
	}
	dq := []byte("x = \"\"\"\n" + strings.Repeat("   # not a comment\n", 300) + "\"\"\"\n")
	if _, ok := blankCommentRuns(dq); ok {
		t.Error("a run inside a double-quoted triple string was blanked")
	}
}
