package parse

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A long list of lists costs what its length does: a form's place is looked
// for among its first few arguments only.
func TestLispCallsOfALongList(t *testing.T) {
	for language, src := range map[string]string{
		"commonlisp": "(list " + strings.Repeat("(total 1)\n", 8000) + ")",
		"elisp":      "(list " + strings.Repeat("(total 1)\n", 8000) + ")",
	} {
		p, err := parserForLanguage(language)
		if err != nil {
			t.Fatal(err)
		}
		began := time.Now()
		res, err := p.Parse(context.Background(), "a.lisp", []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if took := time.Since(began); took > 20*time.Second {
			t.Errorf("%s: %v", language, took)
		}
		calls := 0
		for _, r := range res.References {
			if r.Name == "total" {
				calls++
			}
		}
		if calls != 8000 {
			t.Errorf("%s: %d calls of 8000 (%s)", language, calls, res.Status)
		}
		t.Logf("%s: %v", language, time.Since(began))
	}
}
