package api

import (
	"strings"
	"testing"
	"time"
)

// nestedPyTuple is a tuple of one string nested depth brackets deep:
// depth 2 is `(("a",),)`.
func nestedPyTuple(depth int) string {
	return strings.Repeat("(", depth) + `"a",` + strings.Repeat("),", depth-1) + ")"
}

// TestPyTablesDeepNestingBounded: a literal table nested deeper than
// pyMaxTableDepth, or larger than pyMaxTableBytes, is not read as a table,
// and refusing it costs time linear in its size, however deep it goes.
func TestPyTablesDeepNestingBounded(t *testing.T) {
	if _, ok := parsePyTable(nestedPyTuple(pyMaxTableDepth)); !ok {
		t.Errorf("a table nested %d deep is a literal table", pyMaxTableDepth)
	}
	if _, ok := parsePyTable(nestedPyTuple(pyMaxTableDepth + 1)); ok {
		t.Errorf("a table nested %d deep was read; the limit is %d", pyMaxTableDepth+1, pyMaxTableDepth)
	}
	if _, ok := parsePyValue(nestedPyTuple(pyMaxTableDepth + 1)); ok {
		t.Errorf("a value nested %d deep was read; the limit is %d", pyMaxTableDepth+1, pyMaxTableDepth)
	}

	// Many short rows past the size limit: shallow, but too large.
	row := `("GET", "/x", h), `
	big := "[" + strings.Repeat(row, pyMaxTableBytes/len(row)+1) + "]"
	if _, ok := parsePyTable(big); ok {
		t.Errorf("a %d-byte table was read; the limit is %d bytes", len(big), pyMaxTableBytes)
	}

	// A hostile expression: deep and just under the size limit.
	deep := strings.Repeat("(", pyMaxTableBytes/2-8) + strings.Repeat(")", pyMaxTableBytes/2-8)
	start := time.Now()
	if _, ok := parsePyTable(deep); ok {
		t.Error("a hostile nested expression was read as a table")
	}
	if _, ok := parsePyValue(deep); ok {
		t.Error("a hostile nested expression was read as a value")
	}
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Errorf("refusing a %d-byte nested expression took %s", len(deep), d)
	}

	// The same through a module-level assignment the indexer reads.
	src := []byte("DATA = " + nestedPyTuple(pyMaxTableDepth+1) + "\nOK = (\"a\", \"b\")\n")
	if _, ok := PyLiteralTable(src, "DATA"); ok {
		t.Error("PyLiteralTable read a table nested past the limit")
	}
	if _, ok := PyLiteralTable(src, "OK"); !ok {
		t.Error("PyLiteralTable dropped a shallow table next to a deep one")
	}
}

// FuzzPyTables: reading a literal table never panics and finishes each input
// in under 100 ms; a table it reads has at least one row, and a dict has one
// value per key.
func FuzzPyTables(f *testing.F) {
	for _, s := range []string{
		`("a", "b")`, `("a",)`, `("a")`, `["a", ("GET", "/x", h)]`,
		`{"a": "/x", "b": "/y"}`, `{"a", "b"}`, `[k for k in KEYS]`,
		`{"a": "/x", "b"}`, `(SOME.attr, other.thing)`, `((((((`, `))))`,
		`("a\"", 'b\\')`, `[(), [], {}]`, `("a",,)`, `(("a",),)`, nestedPyTuple(40),
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, expr string) {
		var tab pyTable
		var ok bool
		read := func() time.Duration {
			start := time.Now()
			tab, ok = parsePyTable(expr)
			parsePyValue(expr)
			return time.Since(start)
		}
		// A slow read is timed again, so a pause of the fuzz worker (GC, a
		// busy machine) is not taken for the reader's own cost.
		if d := read(); d > 100*time.Millisecond {
			if d2 := read(); d2 > 100*time.Millisecond {
				t.Fatalf("reading a %d-byte table took %s, then %s", len(expr), d, d2)
			}
		}
		if ok && len(tab.keys) == 0 {
			t.Fatalf("table %q read with no rows", expr)
		}
		if tab.dict && len(tab.keys) != len(tab.values) {
			t.Fatalf("dict %q read with %d keys and %d values", expr, len(tab.keys), len(tab.values))
		}
	})
}
