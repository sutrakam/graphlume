package parse

import (
	"strings"
	"testing"

	ts "github.com/odvcencio/gotreesitter"
)

// A step that reads the tree after the query, and panics on it, costs that
// file: the result says the file failed and why, the panic is counted, and
// the indexing run goes on.
func TestExtractionPanicAfterTheQueryCostsOnlyTheFile(t *testing.T) {
	const lang = "lua"
	old, had := sourceTagAdders[lang]
	sourceTagAdders[lang] = func(*ts.Node, *ts.Language, []byte, []ts.Tag) []ts.Tag { panic("boom") }
	t.Cleanup(func() {
		if had {
			sourceTagAdders[lang] = old
		} else {
			delete(sourceTagAdders, lang)
		}
	})
	before := RecoveredPanics.Load()
	res, err := NewRegistry().ForLanguage(lang).Parse(t.Context(), "a.lua", []byte("local function f() end\n"))
	if err != nil {
		t.Fatalf("Parse returned an error for one file's panic: %v", err)
	}
	if res == nil || res.Status != StatusFailed || res.Err == nil || !strings.Contains(res.Err.Error(), "boom") {
		t.Fatalf("result = %+v, want a failed file whose error names the panic", res)
	}
	if RecoveredPanics.Load() <= before {
		t.Fatal("the panic was not counted")
	}
	// The next file of the language is read as usual.
	delete(sourceTagAdders, lang)
	if had {
		sourceTagAdders[lang] = old
	}
	res, err = NewRegistry().ForLanguage(lang).Parse(t.Context(), "b.lua", []byte("local function g() end\n"))
	if err != nil || res.Status != StatusOK || len(res.Symbols) != 1 {
		t.Fatalf("next file: res=%+v err=%v", res, err)
	}
}
