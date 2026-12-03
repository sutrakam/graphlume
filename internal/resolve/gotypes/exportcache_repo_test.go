package gotypes

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// snapshot copies the repository's Go sources and module files into a
// temporary directory, so the three runs below see the same bytes even while
// the working tree is being edited.
func snapshot(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable entry is not part of the snapshot
		}
		name := d.Name()
		if d.IsDir() {
			if p != src && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") && name != "go.mod" && name != "go.sum" && name != "go.work" {
			return nil
		}
		rel, _ := filepath.Rel(src, p)
		b, err := os.ReadFile(p) //nolint:gosec // G304: this repository's own source
		if err != nil {
			return nil //nolint:nilerr // deleted while walking
		}
		out := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0o750); err != nil {
			return err
		}
		return os.WriteFile(out, b, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

// TestExportCacheMatchesTheUncachedCheckOnThisRepository is the differential
// proof on real code: GraphLume's own source, with its real dependencies and
// the standard library, checked without the cache, then cold, then warm. The
// three results must be identical.
func TestExportCacheMatchesTheUncachedCheckOnThisRepository(t *testing.T) {
	if testing.Short() {
		t.Skip("checks the whole repository three times")
	}
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	root = snapshot(t, root)
	dir := t.TempDir()
	off := run(t, root, "", nil)
	cold := run(t, root, dir, nil)
	warm := run(t, root, dir, nil)
	if off.Stats.Dependencies < 50 {
		t.Skipf("only %d dependencies loaded (no module cache?)", off.Stats.Dependencies)
	}
	if cold.Stats.CacheWrites == 0 || warm.Stats.CacheHits == 0 {
		t.Fatalf("the cache was not exercised: cold %+v warm %+v", cold.Stats, warm.Stats)
	}
	t.Logf("deps=%d  uncached=%v (deps %v)  cold=%v (writes %d)  warm=%v (deps %v, hits %d)",
		off.Stats.Dependencies, off.Stats.Elapsed, off.Stats.DepTime, cold.Stats.Elapsed, cold.Stats.CacheWrites,
		warm.Stats.Elapsed, warm.Stats.DepTime, warm.Stats.CacheHits)
	same(t, "cold vs uncached", off, cold)
	same(t, "warm vs uncached", off, warm)
}
