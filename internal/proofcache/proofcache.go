// Package proofcache locates the compiler-index cache and reads, from the
// sidecars beside its indexes, which files' compiler proof is outdated.
//
// It is the read side of the cache internal/pipeline writes, split out so an
// answer can say a file's proof is pending without linking the indexers: the
// pipeline reaches the packages that provision indexers and download them,
// and the MCP server must reach neither (tests/architecture:
// TestNoMCPPathCanEnableSemantic).
package proofcache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// Env overrides where compiler indexes are cached. It must be an absolute
// path. The GitHub Action sets it to a directory inside the workspace so the
// upload step can find the indexes. It is an environment variable, set by the
// user or the CI author, never by the repository, so it cannot be used to
// plant proof.
const Env = "GRAPHLUME_SCIP_CACHE_DIR"

// Base is <user cache dir>/graphlume/scip, the directory every repository's
// compiler cache sits under, for `graphlume clean --global`. It ignores Env:
// an override is the caller's directory, not graphlume's to delete wholesale.
func Base() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("locate the user cache directory for compiler indexes: %w", err)
	}
	return filepath.Join(base, "graphlume", "scip"), nil
}

// Dir is where the compiler indexes for the repository at root are cached
// and kept: <user cache dir>/graphlume/scip/<key>, where key is the first 16
// hex digits of the sha256 of the resolved root.
//
// It used to be <root>/.graphlume/scip. A repository could commit an index
// and a matching sidecar there, and a clone imported them as compiler proof
// without running any indexer. A directory the clone cannot write closes that.
func Dir(root string) (string, error) {
	if o := os.Getenv(Env); o != "" {
		if !filepath.IsAbs(o) {
			return "", fmt.Errorf("%s=%q must be an absolute path", Env, o)
		}
		return filepath.Clean(o), nil
	}
	base, err := Base()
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
	return filepath.Join(base, KeyOf(abs)), nil
}

// KeyOf is the cache key of a resolved, absolute repository root.
func KeyOf(abs string) string {
	sum := sha256.Sum256([]byte(abs))
	return hex.EncodeToString(sum[:])[:16]
}

// LanguageFamily is the file languages the compiler indexer for lang reads
// (an indexer language name, as enrich.Step.Language records it), or nil for
// a language no compiler indexer covers.
func LanguageFamily(lang string) map[string]bool {
	switch lang {
	case "typescript":
		return map[string]bool{"typescript": true, "tsx": true, "javascript": true, "jsx": true, "vue": true, "svelte": true}
	case "python":
		return map[string]bool{"python": true}
	case "java":
		return map[string]bool{"java": true, "kotlin": true, "scala": true}
	case "go":
		return map[string]bool{"go": true}
	case "cpp":
		return map[string]bool{"c": true, "cpp": true}
	case "rust":
		return map[string]bool{"rust": true}
	case "csharp":
		return map[string]bool{"c_sharp": true, "csharp": true}
	case "ruby":
		return map[string]bool{"ruby": true}
	}
	return nil
}

// Pending returns, sorted, the files among paths whose compiler proof is
// outdated: a cached compiler index covers the file's project, and the content
// hash that index recorded for the file is not the hash the run holds now (the
// file was edited, or is new, since the index was built).
//
// It is derived, never stored: the sidecar beside each cached index records the
// hash of every file it was built from, so the mark clears by itself when
// `resolve` writes a new index (or the file is edited back), and cannot be left
// set by a crash. A repository with no cached index has no proof to be pending,
// so nothing is marked. The cost is a directory listing, a stat per sidecar
// and one query over paths: a sidecar is decoded once and kept while its size
// and modification time are unchanged (cachedSidecar), since it runs on every
// answer and records a hash for every file of its project.
func Pending(ctx context.Context, reg *registry.Registry, runID int64, root string, paths []string) ([]string, error) {
	if len(paths) == 0 || root == "" {
		return nil, nil
	}
	dir, err := Dir(root)
	if err != nil {
		return nil, nil //nolint:nilerr // no index directory: no cached proof can be pending
	}
	// The directory is listed, not globbed: it is a path, and brackets or a
	// star in the cache base or the override must not read as a pattern.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil //nolint:nilerr // no cache directory yet (or none readable): no cached proof can be pending
	}
	var sidecars []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".key") {
			sidecars = append(sidecars, filepath.Join(dir, e.Name()))
		}
	}
	if len(sidecars) == 0 {
		return nil, nil
	}
	stamps, err := reg.FileStampsAmong(ctx, runID, paths)
	if err != nil {
		return nil, err
	}
	pending := map[string]bool{}
	for _, sc := range sidecars {
		rec, ok := cachedSidecar(sc)
		if !ok || rec.Files == nil || rec.Language == "" {
			continue
		}
		family := LanguageFamily(rec.Language)
		prefix := ""
		if rec.Dir != "." && rec.Dir != "" {
			prefix = rec.Dir + "/"
		}
		for p, st := range stamps {
			if !family[st.Language] || (prefix != "" && !strings.HasPrefix(p, prefix)) {
				continue
			}
			if rec.Files[p] != st.ContentHash {
				pending[p] = true
			}
		}
	}
	out := make([]string, 0, len(pending))
	for p := range pending {
		out = append(out, p)
	}
	sort.Strings(out)
	return out, nil
}

// sidecar is the part of a cached index's sidecar Pending reads; the pipeline
// writes the whole record.
type sidecar struct {
	Language string            `json:"language,omitempty"`
	Dir      string            `json:"dir,omitempty"`
	Files    map[string]string `json:"files,omitempty"`
}

// sidecarEntry is a decoded sidecar with the size and modification time of
// the file it was read from.
type sidecarEntry struct {
	size  int64
	mtime time.Time
	rec   sidecar
	ok    bool
}

var (
	sidecarMu    sync.Mutex
	sidecarCache = map[string]sidecarEntry{}
	decodes      atomic.Int64
)

// Decodes is how many sidecars Pending has decoded in this process, for a
// test that its cache is used.
func Decodes() int64 { return decodes.Load() }

// cachedSidecar reads the sidecar at path, cached on its path, size and
// modification time: `resolve` rewrites a sidecar when it writes a new index,
// which changes both.
func cachedSidecar(path string) (sidecar, bool) {
	fi, err := os.Stat(path)
	if err != nil {
		sidecarMu.Lock()
		delete(sidecarCache, path)
		sidecarMu.Unlock()
		return sidecar{}, false
	}
	sidecarMu.Lock()
	e, hit := sidecarCache[path]
	sidecarMu.Unlock()
	if hit && e.size == fi.Size() && e.mtime.Equal(fi.ModTime()) {
		return e.rec, e.ok
	}
	decodes.Add(1)
	var rec sidecar
	ok := false
	if raw, err := os.ReadFile(path); err == nil { //nolint:gosec // G304: a sidecar under this repository's compiler cache directory
		ok = json.Unmarshal(raw, &rec) == nil
		if !ok {
			rec = sidecar{}
		}
	}
	sidecarMu.Lock()
	sidecarCache[path] = sidecarEntry{size: fi.Size(), mtime: fi.ModTime(), rec: rec, ok: ok}
	sidecarMu.Unlock()
	return rec, ok
}
