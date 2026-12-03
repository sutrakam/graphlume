package pipeline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func isolateCache(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("LocalAppData", filepath.Join(home, "AppData", "Local"))
	t.Setenv(SCIPCacheEnv, "")
	base, err := os.UserCacheDir()
	if err != nil {
		t.Skip("no user cache directory:", err)
	}
	return base
}

func TestCompilerCacheDirIsOutsideTheRepository(t *testing.T) {
	base := isolateCache(t)
	root := t.TempDir()
	dir, err := CompilerCacheDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(dir, root) {
		t.Fatalf("cache %s is inside the repository %s: a clone could plant proof", dir, root)
	}
	if !strings.HasPrefix(dir, filepath.Join(base, "graphlume", "scip")) {
		t.Fatalf("cache %s is not under the user cache directory %s", dir, base)
	}
	other, err := CompilerCacheDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if other == dir {
		t.Fatal("two repositories share one cache directory")
	}
	pulled, err := PulledCacheDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(pulled) != dir {
		t.Fatalf("pulled dir %s is not inside the cache %s", pulled, dir)
	}
}

func TestCompilerCacheDirOverrideMustBeAbsolute(t *testing.T) {
	isolateCache(t)
	want := t.TempDir()
	t.Setenv(SCIPCacheEnv, want)
	got, err := CompilerCacheDir(t.TempDir())
	if err != nil || got != want {
		t.Fatalf("CompilerCacheDir = %q, %v; want the override %q", got, err, want)
	}
	t.Setenv(SCIPCacheEnv, "relative/dir")
	if _, err := CompilerCacheDir(t.TempDir()); err == nil {
		t.Fatal("a relative override was accepted; it would resolve inside whatever directory the process runs in")
	}
}

// TestAPlantedInRepoIndexIsNotRestored: the old location under the
// repository is never read.
func TestAPlantedInRepoIndexIsNotRestored(t *testing.T) {
	isolateCache(t)
	root := t.TempDir()
	planted := filepath.Join(root, ".graphlume", "scip")
	if err := os.MkdirAll(planted, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(planted, "go-root.key"), []byte(`{"files":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	dir, err := CompilerCacheDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if dir == planted {
		t.Fatal("the cache directory is the in-repository one")
	}
}
