package pipeline

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// TestFullIndexWritesStableKeys: a full index keys every parsed symbol.
func TestFullIndexWritesStableKeys(t *testing.T) {
	h := newHarness(t, map[string]string{
		"a.go": "package p\n\ntype Repo struct{}\n\nfunc (r Repo) Save() {}\n\nfunc Load() {}\n",
		"b.py": "class A:\n    def run(self):\n        pass\n",
	})
	var missing int
	if err := h.db.QueryRowContext(context.Background(), `
		SELECT count(*) FROM symbols WHERE index_run_id = ? AND stable_key IS NULL AND kind <> ?`,
		h.runID, registry.FileCallerKind).Scan(&missing); err != nil {
		t.Fatal(err)
	}
	if missing != 0 {
		t.Errorf("%d symbols of a full index have no stable_key", missing)
	}
}
