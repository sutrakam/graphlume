package uihub

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

func testIndexPath(root string) string { return filepath.Join(root, ".graphlume", "index.db") }

func writeFile(path string) error { return os.WriteFile(path, []byte("db"), 0o600) }

type fixtureIDs struct{ indexed, unindexed, gone string }

// fixture registers three projects under a fresh home: one indexed and
// attached, one with no index, and one whose root was deleted.
func fixture(t *testing.T) (Catalog, fixtureIDs) {
	t.Helper()
	home := t.TempDir()
	base := t.TempDir()
	ctx := context.Background()
	mk := func(name string, index bool) string {
		root := filepath.Join(base, name)
		if err := os.MkdirAll(filepath.Join(root, ".graphlume"), 0o750); err != nil {
			t.Fatal(err)
		}
		if index {
			if err := os.WriteFile(testIndexPath(root), []byte("db"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := multirepo.RegisterProject(ctx, home, multirepo.ProjectEntry{Name: name, RootPath: root}); err != nil {
			t.Fatal(err)
		}
		return root
	}
	mk("alpha", true)
	mk("beta", false)
	gone := mk("gamma", true)
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	if err := multirepo.MutateHubState(ctx, home, func(s *multirepo.HubState) error { s.Attach("alpha"); return nil }); err != nil {
		t.Fatal(err)
	}
	return Catalog{Home: home, IndexPath: testIndexPath}, fixtureIDs{indexed: "alpha", unindexed: "beta", gone: "gamma"}
}
