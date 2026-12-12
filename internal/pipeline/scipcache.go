package pipeline

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/proofcache"
)

// SCIPCacheEnv overrides where compiler indexes are cached (proofcache.Env).
const SCIPCacheEnv = proofcache.Env

// CompilerCacheBase is <user cache dir>/graphlume/scip (proofcache.Base).
func CompilerCacheBase() (string, error) { return proofcache.Base() }

// CompilerCacheDir is where the compiler indexes for the repository at root
// are cached and kept (proofcache.Dir).
func CompilerCacheDir(root string) (string, error) { return proofcache.Dir(root) }

func compilerCacheKeyOf(abs string) string { return proofcache.KeyOf(abs) }

// PulledCacheDir is where `graphlume scip pull` puts downloaded indexes for
// the repository at root.
func PulledCacheDir(root string) (string, error) {
	dir, err := CompilerCacheDir(root)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "pulled"), nil
}

// sidecarFiles lists, sorted, the *.key sidecars in dir. The directory is
// listed, not globbed: it is a path, and brackets or a star in the cache base
// or SCIPCacheEnv must not read as a pattern. A directory that cannot be read
// holds no sidecar.
func sidecarFiles(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".key") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}
