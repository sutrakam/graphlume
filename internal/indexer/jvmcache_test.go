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

// distTree writes an extracted distribution under root: files in several
// directories, all carrying the archive's old timestamps, with directories
// and the marker dated at extraction.
func distTree(t *testing.T, root, marker string, fileTime, extracted time.Time) {
	t.Helper()
	for _, rel := range []string{"bin/java", "lib/modules", "lib/server/libjvm.so", "conf/security/java.security"} {
		f := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(f), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, make([]byte, 100), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(f, fileTime, fileTime); err != nil {
			t.Fatal(err)
		}
	}
	if marker != "" {
		m := filepath.Join(root, marker)
		if err := os.WriteFile(m, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(m, extracted, extracted); err != nil {
			t.Fatal(err)
		}
	}
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, _ error) error {
		if d != nil && d.IsDir() {
			_ = os.Chtimes(p, extracted, extracted)
		}
		return nil
	})
}

func TestJVMCacheExtractedDistributionIsOneUnit(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	built := time.Date(1980, 2, 1, 0, 0, 0, 0, time.UTC)
	jdk := filepath.Join(home, ".cache/coursier/arc/https/github.com/adoptium/temurin17/OpenJDK17-jdk_x64_linux.tar.gz")
	distTree(t, jdk, "", built, now.Add(-24*time.Hour))
	gradle := filepath.Join(home, ".gradle/wrapper/dists/gradle-8.5-bin/abc123")
	distTree(t, gradle, "gradle-8.5-bin.zip.ok", built, now.Add(-24*time.Hour))
	if err := os.WriteFile(filepath.Join(home, jvmWarmedMarker), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	// Extracted yesterday: the archive's old file times do not make it stale.
	removed, err := PruneJVMCache(home, 1<<30, now)
	if err != nil || removed != 0 {
		t.Fatalf("removed %d, err %v; want the fresh distributions kept", removed, err)
	}
	for _, root := range []string{jdk, gradle} {
		if _, err := os.Stat(filepath.Join(root, "lib/server/libjvm.so")); err != nil {
			t.Errorf("a freshly extracted distribution lost a file: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, jvmWarmedMarker)); err != nil {
		t.Error("the warmed marker went although nothing was pruned")
	}

	// Over the cap by one distribution: it goes whole, never part way.
	removed, err = PruneJVMCache(home, 500, now)
	if err != nil || removed != 1 {
		t.Fatalf("removed %d, err %v; want exactly one distribution", removed, err)
	}
	gone := 0
	for _, root := range []string{jdk, gradle} {
		if _, err := os.Stat(root); os.IsNotExist(err) {
			gone++
			continue
		}
		for _, rel := range []string{"bin/java", "lib/modules", "lib/server/libjvm.so", "conf/security/java.security"} {
			if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
				t.Errorf("a kept distribution is half there: %v", err)
			}
		}
	}
	if gone != 1 {
		t.Errorf("%d distributions removed whole, want 1", gone)
	}

	// Unused past the age limit, it goes whole as well.
	removed, err = PruneJVMCache(home, 1<<30, now.Add(JVMCacheMaxAge+48*time.Hour))
	if err != nil || removed != 1 {
		t.Fatalf("removed %d, err %v; want the stale distribution", removed, err)
	}
	for _, root := range []string{jdk, gradle} {
		if _, err := os.Stat(root); !os.IsNotExist(err) {
			t.Errorf("%s survived the age pass (err %v)", root, err)
		}
	}
}
