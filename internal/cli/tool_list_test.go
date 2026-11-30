package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
)

// W-15: tool list refused to run without an index, though the tool list does
// not depend on one. P-5: its headline (2,800 on minimal) was about 17% under
// the definitions tools/list sends (3,379 by wire_bytes, 3,509 with the
// JSON-RPC envelope).
func TestToolListWorksWithoutAnIndexAndCountsTheWire(t *testing.T) {
	root := isolate(t)
	out, err := run(t, root, "tool", "list", "--profile", "minimal", "--json")
	if err != nil {
		t.Fatalf("tool list without an index: %v\n%s", err, out)
	}
	var doc struct {
		Tools []struct {
			Name       string `json:"name"`
			WireBytes  int    `json:"wire_bytes"`
			WireTokens int    `json:"wire_tokens"`
		} `json:"tools"`
		TotalEstimated int `json:"total_estimated_tokens"`
		TotalWire      int `json:"total_wire_tokens"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if len(doc.Tools) == 0 {
		t.Fatal("no tools listed")
	}
	want := 0
	for _, tl := range doc.Tools {
		w := int(devmcp.EstimateTokens(int64(tl.WireBytes)))
		if tl.WireTokens != w {
			t.Errorf("%s: wire_tokens %d, want %d", tl.Name, tl.WireTokens, w)
		}
		want += w
	}
	if doc.TotalWire != want || doc.TotalWire <= doc.TotalEstimated {
		t.Errorf("total_wire_tokens = %d, want %d (> schema estimate %d)", doc.TotalWire, want, doc.TotalEstimated)
	}
	if _, err := os.Stat(filepath.Join(root, IndexDir)); err == nil {
		t.Error("tool list created .graphlume in a project nobody initialised")
	}
}
