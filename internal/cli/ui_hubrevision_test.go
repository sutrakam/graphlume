package cli

import (
	stdctx "context"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/uihub"
)

// The hub keeps one revision reader per project: a relocate replaces it and a
// detach drops it, so readers do not pile up for paths no longer served.
func TestHubRevisionReadersFollowProjects(t *testing.T) {
	cat := uihub.Catalog{Home: t.TempDir(), IndexPath: func(root string) string { return filepath.Join(root, "index.db") }}
	revs := newHubRevisions(cat)
	ctx := stdctx.Background()
	a, b := t.TempDir(), t.TempDir()
	revs.Read(ctx, uihub.Project{ID: "p", Path: a})
	revs.Read(ctx, uihub.Project{ID: "p", Path: a})
	revs.Read(ctx, uihub.Project{ID: "q", Path: b})
	if n := revs.len(); n != 2 {
		t.Fatalf("%d readers for two projects", n)
	}
	revs.Read(ctx, uihub.Project{ID: "p", Path: b}) // relocated
	if n := revs.len(); n != 2 {
		t.Errorf("%d readers after a relocate; want the old one replaced", n)
	}
	revs.Forget("q")
	if n := revs.len(); n != 1 {
		t.Errorf("%d readers after a detach; want 1", n)
	}
}
