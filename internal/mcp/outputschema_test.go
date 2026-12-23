package mcp

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
)

func outputSchemaOf(t *testing.T, fs fullServer, tool string) map[string]any {
	t.Helper()
	listed, err := fs.sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range listed.Tools {
		if tl.Name == tool {
			raw, _ := json.Marshal(tl.OutputSchema)
			var m map[string]any
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatal(err)
			}
			return m
		}
	}
	t.Fatalf("no tool %q", tool)
	return nil
}

// The items array names the fields an agent reads, each optional.
func TestOutputSchemaItemsTyped(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	for _, tool := range []string{"callers", "outline", "search"} {
		sc := outputSchemaOf(t, fs, tool)
		items, _ := sc["properties"].(map[string]any)["items"].(map[string]any)
		elem, _ := items["items"].(map[string]any)
		props, _ := elem["properties"].(map[string]any)
		want := map[string]string{"kind": "string", "name": "string", "path": "string", "line": "integer", "confidence": "string", "why": "string"}
		for name, typ := range want {
			p, _ := props[name].(map[string]any)
			if p["type"] != typ {
				t.Errorf("%s: items.%s type = %v, want %s", tool, name, p["type"], typ)
			}
		}
		if _, has := elem["required"]; has {
			t.Errorf("%s: item fields must all be optional, got required %v", tool, elem["required"])
		}
	}
}

// A client that validates strictly still accepts every answer: the root
// requirement is unchanged and the item schema is open, so a field it does not
// name (fqn, excerpt, relevance), an empty item or an absent items passes.
func TestOutputSchemaBackwardCompatible(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain)
	sc := outputSchemaOf(t, fs, "callers")
	if req, _ := sc["required"].([]any); len(req) != 1 || req[0] != "summary" {
		t.Errorf("root required = %v, want [summary]", sc["required"])
	}
	raw, _ := json.Marshal(sc)
	var schema jsonschema.Schema
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, doc := range map[string]string{
		"extra item fields": `{"summary":"s","items":[{"kind":"function","name":"f","line":3,"fqn":"a.f","excerpt":"x","relevance":0.5,"content_hash":"h"}]}`,
		"empty item":        `{"summary":"s","items":[{}]}`,
		"no items":          `{"summary":"s"}`,
		"extra root field":  `{"summary":"s","next_offset":4,"provenance":{"a":1}}`,
	} {
		var inst any
		_ = json.Unmarshal([]byte(doc), &inst)
		if err := resolved.Validate(inst); err != nil {
			t.Errorf("%s was refused: %v", name, err)
		}
	}
	var bad any
	_ = json.Unmarshal([]byte(`{"summary":"s","items":[{"line":"three"}]}`), &bad)
	if resolved.Validate(bad) == nil {
		t.Error("a string line should not validate against the typed schema")
	}
}
