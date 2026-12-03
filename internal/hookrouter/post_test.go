package hookrouter

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// The MCP tool_response shape is not documented, so the recorder reads any
// JSON: a CallToolResult, a bare content array, or JSON inside a text block.
func TestFocusHitsReadsAnyShape(t *testing.T) {
	structured := `{"content":[{"type":"text","text":"Charge is defined at billing/charge.go:120"}],
	  "structuredContent":{"summary":"x","items":[
	    {"kind":"function","name":"Charge","path":"billing/charge.go","line":120},
	    {"kind":"caller","name":"Pay","path":"api/pay.go","line":44},
	    {"kind":"caller","name":"Retry","path":"billing/charge.go","line":300}]}}`
	textOnly := `[{"type":"text","text":"{\"items\":[{\"path\":\"a/b.go\",\"line\":9}]}"}]`
	for name, c := range map[string]struct {
		raw  string
		want []Hit
	}{
		"structured":   {structured, []Hit{{"billing/charge.go", 120}, {"api/pay.go", 44}}},
		"json in text": {textOnly, []Hit{{"a/b.go", 9}}},
		"string":       {`"no places here"`, nil},
		"not json":     {`{`, nil},
		"empty":        {``, nil},
	} {
		if got := FocusHits(json.RawMessage(c.raw)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestFocusHitsIsBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"items":[`)
	for i := 0; i < 100; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"path":"f` + strings.Repeat("x", i%50) + `.go","line":1}`)
	}
	b.WriteString(`]}`)
	if n := len(FocusHits(json.RawMessage(b.String()))); n > maxHits {
		t.Fatalf("%d hits, bound is %d", n, maxHits)
	}
}

func TestGraphLumeTool(t *testing.T) {
	for name, want := range map[string]bool{"mcp__graphlume__graphlume": true, "mcp__graphlume__explore": true,
		"mcp__other__explore": false, "Read": false, "mcp__graphlumex__a": false} {
		if GraphLumeTool(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
}
