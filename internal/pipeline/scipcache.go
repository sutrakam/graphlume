package pipeline

import (
	"path/filepath"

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
