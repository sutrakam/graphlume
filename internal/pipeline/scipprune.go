package pipeline

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// compilerCachePruneStamp, under CompilerCacheBase, records the last prune so
// it runs at most once a day however many repositories enrich.
const compilerCachePruneStamp = ".last-prune"

// PruneCompilerCache removes the compiler caches of repositories that are no
// longer in use: a directory under CompilerCacheBase whose key is not in
// keep (the keys of the registered repositories, see CompilerCacheKey) and in
// which nothing changed for maxAge. A registered repository's cache is never
// removed. It runs at most once per day unless force is set, and returns how
// many caches it removed and the bytes they held.
func PruneCompilerCache(keep map[string]bool, maxAge time.Duration, force bool) (removed int, freed int64, err error) {
	base, err := CompilerCacheBase()
	if err != nil {
		return 0, 0, err
	}
	stamp := filepath.Join(base, compilerCachePruneStamp)
	if fi, serr := os.Stat(stamp); serr == nil && !force && time.Since(fi.ModTime()) < 24*time.Hour {
		return 0, 0, nil
	}
	entries, err := os.ReadDir(base)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	cutoff := time.Now().Add(-maxAge)
	for _, e := range entries {
		if !e.IsDir() || keep[e.Name()] || len(e.Name()) != 16 {
			continue
		}
		dir := filepath.Join(base, e.Name())
		newest, size := time.Time{}, int64(0)
		_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return nil //nolint:nilerr // an unreadable entry only makes the cache look older
			}
			if info, ierr := d.Info(); ierr == nil {
				if info.ModTime().After(newest) {
					newest = info.ModTime()
				}
				if !d.IsDir() {
					size += info.Size()
				}
			}
			return nil
		})
		if newest.After(cutoff) {
			continue
		}
		if rerr := os.RemoveAll(dir); rerr == nil {
			removed++
			freed += size
		}
	}
	if err := os.MkdirAll(base, 0o750); err == nil {
		_ = os.WriteFile(stamp, nil, 0o600)
		now := time.Now()
		_ = os.Chtimes(stamp, now, now)
	}
	return removed, freed, nil
}

// CompilerCacheKey is the directory name CompilerCacheDir uses for root
// (ignoring SCIPCacheEnv).
func CompilerCacheKey(root string) string {
	abs, err := filepath.Abs(root)
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	return compilerCacheKeyOf(abs)
}
