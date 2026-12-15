package parse

import (
	"context"
	"testing"
)

// TestGoCallableFields checks which Go struct fields are flagged as fields a
// call may be made through (lang_go_fields.go).
func TestGoCallableFields(t *testing.T) {
	src := `package app

import "time"

type StrategyFunc func() int

type Cfg struct {
	Inline   func() int
	Named    StrategyFunc
	Wrapped  (func())
	Count    int
	Ptr      *Cfg
	Dur      time.Duration
	List     []StrategyFunc
	Lookup   map[string]int
}
`
	res, err := NewRegistry().ForFile("cfg.go").Parse(context.Background(), "cfg.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"Inline": true, "Named": true, "Wrapped": true,
		"Count": false, "Ptr": false, "Dur": false, "List": false, "Lookup": false}
	seen := map[string]bool{}
	for _, s := range res.Symbols {
		w, ok := want[s.Name]
		if !ok || s.Kind != "field" {
			continue
		}
		seen[s.Name] = true
		if s.Callable != w {
			t.Errorf("field %s: Callable = %v, want %v", s.Name, s.Callable, w)
		}
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("field %s not indexed", name)
		}
	}
}
