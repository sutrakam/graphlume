package jsonschema

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

type inner struct {
	Inner bool `json:"inner"`
}

// sample has one field of every shape Render distinguishes: an embedded
// struct, a string, an omitempty int, a slice, an omitzero map, a raw
// message, bytes, a TextMarshaler and a skipped field.
type sample struct {
	inner
	Name  string             `json:"name"`
	Count int                `json:"count,omitempty"`
	Tags  []string           `json:"tags"`
	Meta  map[string]float64 `json:"meta,omitzero"`
	Raw   json.RawMessage    `json:"raw,omitempty"`
	Blob  []byte             `json:"blob,omitempty"`
	When  time.Time          `json:"when"`
	Skip  string             `json:"-"`
}

func sampleValue() sample {
	return sample{
		inner: inner{Inner: true}, Name: "n", Count: 1, Tags: []string{"t"},
		Meta: map[string]float64{"m": 1}, Raw: json.RawMessage(`{}`), Blob: []byte("b"),
		When: time.Unix(0, 0).UTC(), Skip: "s",
	}
}

const sampleGolden = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "properties": {
    "blob": {
      "type": "string"
    },
    "count": {
      "type": "integer"
    },
    "inner": {
      "type": "boolean"
    },
    "meta": {
      "additionalProperties": {
        "type": "number"
      },
      "type": "object"
    },
    "name": {
      "type": "string"
    },
    "raw": {},
    "schema_version": {
      "const": 1,
      "description": "The version of this document's shape. It changes only when a field is removed or its meaning changes.",
      "type": "integer"
    },
    "tags": {
      "items": {
        "type": "string"
      },
      "type": "array"
    },
    "when": {
      "type": "string"
    }
  },
  "required": [
    "inner",
    "name",
    "tags",
    "when"
  ],
  "title": "sample",
  "type": "object"
}
`

func TestRenderGolden(t *testing.T) {
	got, err := Render("sample", sampleValue(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != sampleGolden {
		t.Errorf("Render(sample) =\n%s\nwant\n%s", got, sampleGolden)
	}
}

func TestRenderIsValidJSONAndCarriesTheVersion(t *testing.T) {
	got, err := Render("sample", sampleValue(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(got) {
		t.Fatalf("Render wrote invalid JSON:\n%s", got)
	}
	if !bytes.HasSuffix(got, []byte("}\n")) {
		t.Errorf("Render does not end with a newline: %q", got[len(got)-3:])
	}
	var doc struct {
		Schema     string `json:"$schema"`
		Title      string `json:"title"`
		Properties map[string]struct {
			Const *int   `json:"const"`
			Type  string `json:"type"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(got, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Schema != "https://json-schema.org/draft/2020-12/schema" || doc.Title != "sample" {
		t.Errorf("$schema %q, title %q", doc.Schema, doc.Title)
	}
	v := doc.Properties["schema_version"]
	if v.Const == nil || *v.Const != 7 || v.Type != "integer" {
		t.Errorf("schema_version = %+v, want an integer const 7", v)
	}
	if _, ok := doc.Properties["Skip"]; ok {
		t.Error(`a json:"-" field is in the schema`)
	}
}

func TestRenderIsDeterministicAndFollowsPointers(t *testing.T) {
	v := sampleValue()
	a, err := Render("sample", v, 1)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Render("sample", &v, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Errorf("Render of a pointer differs from Render of the value:\n%s\n%s", a, b)
	}
	for i := 0; i < 5; i++ {
		c, _ := Render("sample", v, 1)
		if !bytes.Equal(a, c) {
			t.Fatalf("run %d differs from the first", i)
		}
	}
}

func TestRenderRefusesWhatIsNotAStruct(t *testing.T) {
	for _, v := range []any{42, "s", []int{1}, nil, new(int)} {
		if _, err := Render("x", v, 1); err == nil || !strings.Contains(err.Error(), "x is not a struct") {
			t.Errorf("Render(%T) error = %v, want \"x is not a struct\"", v, err)
		}
	}
}

type node struct {
	Name string `json:"name"`
	Next *node  `json:"next,omitempty"`
}

// A recursive type must end at maxDepth instead of recursing forever.
func TestRenderStopsOnARecursiveType(t *testing.T) {
	got, err := Render("node", node{Name: "a", Next: &node{Name: "b"}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(got) {
		t.Fatalf("invalid JSON for a recursive type:\n%s", got)
	}
	if n := strings.Count(string(got), `"next"`); n == 0 || n > maxDepth {
		t.Errorf("%d nested next properties, want between 1 and %d", n, maxDepth)
	}
}
