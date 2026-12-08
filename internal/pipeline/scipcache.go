package pipeline

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// SCIPCacheEnv overrides where compiler indexes are cached. It must be an
// absolute path. The GitHub Action sets it to a directory inside the
// workspace so the upload step can find the indexes. It is an environment
// variable, set by the user or the CI author, never by the repository, so it
// cannot be used to plant proof.
const SCIPCacheEnv = "GRAPHLUME_SCIP_CACHE_DIR"

// CompilerCacheBase is <user cache dir>/graphlume/scip, the directory every
// repository's compiler cache sits under, for `graphlume clean --global`. It
// ignores SCIPCacheEnv: an override is the caller's directory, not
// graphlume's to delete wholesale.
func CompilerCacheBase() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("locate the user cache directory for compiler indexes: %w", err)
	}
	return filepath.Join(base, "graphlume", "scip"), nil
}

// CompilerCacheDir is where the compiler indexes for the repository at root
// are cached and kept: <user cache dir>/graphlume/scip/<key>, where key is
// the first 16 hex digits of the sha256 of the resolved root.
//
// It used to be <root>/.graphlume/scip. A repository could commit an index
// and a matching sidecar there, and a clone imported them as compiler proof
// without running any indexer. A directory the clone cannot write closes that.
func CompilerCacheDir(root string) (string, error) {
	if o := os.Getenv(SCIPCacheEnv); o != "" {
		if !filepath.IsAbs(o) {
			return "", fmt.Errorf("%s=%q must be an absolute path", SCIPCacheEnv, o)
		}
		return filepath.Clean(o), nil
	}
	base, err := CompilerCacheBase()
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	return filepath.Join(base, compilerCacheKeyOf(abs)), nil
}

func compilerCacheKeyOf(abs string) string {
	sum := sha256.Sum256([]byte(abs))
	return hex.EncodeToString(sum[:])[:16]
}

// PulledCacheDir is where `graphlume scip pull` puts downloaded indexes for
// the repository at root.
func PulledCacheDir(root string) (string, error) {
	dir, err := CompilerCacheDir(root)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "pulled"), nil
}
