package registry

import (
	"encoding/json"
	"reflect"
	"sort"
	"testing"
)

// TestResolutionStatsJSONKeys: the stats are embedded in dead-code,
// communities and every capability report's completeness block, so their
// keys follow the snake_case JSON contract.
func TestResolutionStatsJSONKeys(t *testing.T) {
	b, err := json.Marshal(ResolutionStats{})
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(doc))
	for k := range doc {
		got = append(got, k)
	}
	sort.Strings(got)
	want := []string{"ambiguous", "by_compiler", "ignored", "pending", "resolved", "total", "unresolved"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("keys = %v, want %v", got, want)
	}
}
