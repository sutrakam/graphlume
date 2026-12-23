package pipeline

import (
	"context"
	"strings"
	"testing"
)

// TestNarrowingSeesPastTheWindow: test_x.py's own helper is past the
// 1,000-row candidate window; the same-file rule must still find it.
func TestNarrowingSeesPastTheWindow(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 1000; i++ {
		b.WriteString("def helper():\n    pass\n\n")
	}
	h := newHarness(t, map[string]string{
		"tests/conftest.py": "def helper():\n    pass\n",
		"tests/d/many.py":   b.String(),
		"tests/test_x.py":   "def helper():\n    pass\n\ndef test_a():\n    helper()\n",
	})
	if _, err := Resolve(context.Background(), h.reg, h.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	var path string
	if err := h.db.QueryRowContext(context.Background(), `
		SELECT f.path FROM edges_v e
		  JOIN symbols src ON src.id = e.src_id
		  JOIN symbols d ON d.id = e.dst_id JOIN files f ON f.id = d.file_id
		 WHERE e.index_run_id = ? AND src.name = 'test_a' AND d.name = 'helper'`, h.runID).Scan(&path); err != nil {
		t.Fatal(err)
	}
	if path != "tests/test_x.py" {
		t.Errorf("test_a's call bound to helper in %s, want tests/test_x.py (its own file)", path)
	}
}
