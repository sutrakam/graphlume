package mcp

import (
	"reflect"
	"strings"
	"testing"
)

// TestGraphToolNamesEdgesView: edges carries kind, source and evidence file
// as ids, so the graph tool must point agents at edges_v for those names.
func TestGraphToolNamesEdgesView(t *testing.T) {
	parallelTest(t)
	if d := toolDescriptions()["graph"]; !strings.Contains(d, "edges_v") {
		t.Errorf("graph description does not name edges_v: %q", d)
	}
	f, _ := reflect.TypeOf(searchGraphArgs{}).FieldByName("Query")
	if s := f.Tag.Get("jsonschema"); !strings.Contains(s, "edges_v") {
		t.Errorf("graph query schema does not name edges_v: %q", s)
	}
}
