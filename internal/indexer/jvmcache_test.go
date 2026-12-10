package indexer

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// cacheEntry writes one cached artifact (a directory holding size bytes) last
// used at when.
func cacheEntry(t *testing.T, home, rel string, size int, when time.Time) string {
	t.Helper()
	dir := filepath.Join(home, rel)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(dir, "artifact.jar")
	if err := os.WriteFile(f, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(f, when, when); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestJVMCachePrunedBySize(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	oldest := cacheEntry(t, home, ".m2/repository/org/a/1.0", 400, now.Add(-10*24*time.Hour))
	older := cacheEntry(t, home, ".gradle/caches/modules-2/files-2.1/org/b/2.0/abc", 400, now.Add(-5*24*time.Hour))
	recent := cacheEntry(t, home, ".cache/coursier/v1/https/repo/org/c/3.0", 400, now.Add(-time.Hour))
	stale := cacheEntry(t, home, ".m2/repository/org/d/0.1", 10, now.Add(-61*24*time.Hour))
	if err := os.WriteFile(filepath.Join(home, jvmWarmedMarker), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	removed, err := PruneJVMCache(home, 500, now)
	if err != nil {
		t.Fatalf("PruneJVMCache: %v", err)
	}
	if removed != 3 {
		t.Errorf("removed %d entries, want 3 (the stale one by age, then the two least recently used)", removed)
	}
	for _, gone := range []string{stale, oldest, older} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s survived (err %v)", gone, err)
		}
	}
	if _, err := os.Stat(recent); err != nil {
		t.Errorf("the most recently used entry was removed: %v", err)
	}
	// What a warmed home promised (a JDK and a build's dependencies) may be
	// gone, so the next build goes online again.
	if _, err := os.Stat(filepath.Join(home, jvmWarmedMarker)); !os.IsNotExist(err) {
		t.Errorf("the warmed marker survived a prune that removed entries")
	}
	// Directories emptied by the prune go too.
	if _, err := os.Stat(filepath.Join(home, ".m2/repository/org")); !os.IsNotExist(err) {
		t.Errorf("an emptied directory survived (err %v)", err)
	}
}

func TestJVMCacheUnderCapUntouched(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	kept := cacheEntry(t, home, ".m2/repository/org/a/1.0", 100, now.Add(-24*time.Hour))
	if err := os.WriteFile(filepath.Join(home, jvmWarmedMarker), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	removed, err := PruneJVMCache(home, 500, now)
	if err != nil || removed != 0 {
		t.Fatalf("removed %d, err %v; want nothing", removed, err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(home, jvmWarmedMarker)); err != nil {
		t.Error("the warmed marker went although nothing was pruned")
	}
}

func TestParseCacheSize(t *testing.T) {
	for in, want := range map[string]int64{"5g": 5 << 30, "512m": 512 << 20, "10k": 10 << 10, "100": 100, "7B": 7} {
		got, err := ParseCacheSize(in)
		if err != nil || got != want {
			t.Errorf("ParseCacheSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	if _, err := ParseCacheSize("five"); err == nil {
		t.Error("a size that is not one was accepted")
	}
}
