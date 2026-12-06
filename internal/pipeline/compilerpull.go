package pipeline

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/scip"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/scipimport"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Compiler indexes built in CI, reused on a laptop.
//
// The GraphLume Action uploads .graphlume/scip (each project's .scip and its
// .key sidecar) as an artifact; `graphlume scip pull` downloads one into
// PulledCacheDir. A pulled index is never trusted for a file it was not built
// from: its sidecar records the content hash of every source file the indexer
// read, and a document is imported only when the working tree's file has that
// hash today. The cache key is not compared, because it also covers what only
// the machine that ran the indexer has (its dependency directory, its tool
// binary); the sources are what a document's positions describe.
//
// When every source file of a project matches, and the indexer version is the
// one this machine would run, the pulled index becomes the project's cached
// index and resolve does not run the indexer for it at all.

// CodeStaleArtifact: a pulled index was built from sources that no longer
// match the working tree in any file.
const CodeStaleArtifact = "stale_artifact"

// CodeConfigMismatch: a pulled index was built from another build
// configuration (package.json, lock file, tsconfig, pom.xml ...) than this checkout has.
const CodeConfigMismatch = "config_mismatch"

// CodeDigestMismatch: a pulled index is not the file CI built: its SHA-256 is
// not the one its sidecar records. It is removed, not imported.
const CodeDigestMismatch = "digest_mismatch"

// PulledImport is what ImportPulled did with one pulled index.
type PulledImport struct {
	File      string                  `json:"file"`
	Dir       string                  `json:"dir"`
	Language  string                  `json:"language"`
	Documents int                     `json:"documents"` // source files the sidecar records
	Matched   int                     `json:"matched"`   // of them, unchanged in the working tree
	Code      string                  `json:"code,omitempty"`
	Detail    string                  `json:"detail,omitempty"`
	Import    scipimport.ImportResult `json:"-"`
}

// matchPulled compares a pulled sidecar's file hashes with the current ones.
// full means the index describes exactly the project's sources as they are:
// every recorded file unchanged and no source file it does not record.
func matchPulled(sc cacheSidecar, current map[string]string) (matched map[string]bool, full bool) {
	matched = make(map[string]bool, len(sc.Files))
	for path, h := range sc.Files {
		if h != "" && current[path] == h {
			matched[path] = true
		}
	}
	return matched, len(matched) == len(sc.Files) && len(current) == len(sc.Files)
}

// pulledSidecars lists the pulled sidecars that sit beside a pulled index of
// the size they record, by file name.
func pulledSidecars(root string) []string {
	dir, err := PulledCacheDir(root)
	if err != nil {
		return nil
	}
	keys, _ := filepath.Glob(filepath.Join(dir, "*.key"))
	sort.Strings(keys)
	return keys
}

func pulledIndexFor(key string) string { return strings.TrimSuffix(key, ".key") + ".scip" }

// pulledProject is the project a pulled sidecar describes.
func pulledProject(sc cacheSidecar) indexer.Project {
	dir := sc.Dir
	if dir == "" {
		dir = "."
	}
	return indexer.Project{Language: indexer.Language(sc.Language), Dir: dir}
}

// ImportPulled imports every pulled index's documents whose source files are
// unchanged, and reports each index. An index with no unchanged file is not
// read and reports CodeStaleArtifact.
func ImportPulled(ctx context.Context, reg *registry.Registry, runID int64, root string) ([]PulledImport, error) {
	files, err := reg.Files(ctx, runID)
	if err != nil {
		return nil, err
	}
	var out []PulledImport
	marks := &scipimport.MarkScope{}
	for _, key := range pulledSidecars(root) {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		pi := PulledImport{File: filepath.Base(pulledIndexFor(key))}
		sc, ok := readSidecar(key)
		if !ok || sc.Files == nil || sc.Language == "" {
			pi.Code, pi.Detail = CodeOther, "the sidecar records no source hashes; the Action that built it is older than this binary"
			out = append(out, pi)
			continue
		}
		p := pulledProject(sc)
		pi.Dir, pi.Language, pi.Documents = p.Dir, sc.Language, len(sc.Files)
		switch state, digest := checkIndexFile(pulledIndexFor(key), sc); state {
		case indexAbsent:
			pi.Code, pi.Detail = CodeOther, "the index beside the sidecar is missing or not the file it describes"
			out = append(out, pi)
			continue
		case indexTampered:
			discardPulled(key)
			pi.Code, pi.Detail = CodeDigestMismatch, "the index's SHA-256 is not the one its sidecar records, so it is not the file CI built; it was removed, not imported (pull again)"
			out = append(out, pi)
			continue
		case indexUnverified:
			// An artifact an older Action built records no digest. It was
			// extracted just now from the zip whose digest the pull checked:
			// recorded here, it is what adoptPulled verifies later.
			_ = stampIndexDigest(key, sc, digest)
		}
		if sc.BuildInputs != "" && sc.BuildInputs != buildInputsDigest(root, filepath.Join(root, filepath.FromSlash(p.Dir))) {
			pi.Code, pi.Detail = CodeConfigMismatch, "CI built this index from another build configuration (package.json, lock file, tsconfig, pom.xml ...) than this checkout has"
			out = append(out, pi)
			continue
		}
		matched, _ := matchPulled(sc, projectFileHashes(p, files))
		pi.Matched = len(matched)
		if pi.Matched == 0 {
			pi.Code, pi.Detail = CodeStaleArtifact, "no source file is as it was when CI built this index"
			out = append(out, pi)
			continue
		}
		imp := scipimport.NewImporter(reg, runID, scip.Options{
			RepoRoot: root,
			Skip:     func(repoPath string) bool { return !matched[repoPath] },
		}).ShareMarkScope(marks)
		res, err := imp.Import(ctx, pulledIndexFor(key))
		if err != nil {
			pi.Code, pi.Detail = CodeOther, firstLine(err.Error())
		}
		pi.Import = res
		out = append(out, pi)
	}
	return out, nil
}

// adoptPulled makes a pulled index the cached index of p when it describes
// exactly p's sources today and was written by the indexer version this run
// would use, so the indexer need not run. It reports whether it did.
//
// The bytes copied are hashed as they are written; when the pulled sidecar
// records a SHA-256 and they do not have it, the pulled index is discarded
// and nothing is adopted. A pulled sidecar without one (an older Action, an
// older `scip pull`) is adopted on size as before, and the local sidecar
// records the digest of what was copied.
func adoptPulled(root, dir string, p indexer.Project, key string, files []model.File, version, fingerprint, buildConfig string, log *slog.Logger) bool {
	pulledDir, err := PulledCacheDir(root)
	if err != nil {
		return false
	}
	pulledKey := filepath.Join(pulledDir, slugOf(p)+".key")
	sc, ok := readSidecar(pulledKey)
	if !ok || sc.Files == nil || sc.Language != string(p.Language) || pulledProject(sc).Dir != p.Dir {
		return false
	}
	if version == "" || sc.ToolVersion != version {
		return false
	}
	if sc.BuildConfig != "" && sc.BuildConfig != buildConfig {
		return false
	}
	if _, full := matchPulled(sc, projectFileHashes(p, files)); !full {
		return false
	}
	src := pulledIndexFor(pulledKey)
	fi, err := os.Lstat(src)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != sc.Size {
		return false
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false
	}
	digest, n, err := copyIndexHashed(src, indexPath(dir, p))
	if err != nil {
		removeCachedIndex(dir, p)
		return false
	}
	if n != sc.Size {
		removeCachedIndex(dir, p)
		return false
	}
	if sc.SHA256 != "" && !strings.EqualFold(digest, sc.SHA256) {
		removeCachedIndex(dir, p)
		discardPulled(pulledKey)
		logDiscardedPulled(log, pulledKey, sc.SHA256, digest)
		return false
	}
	if err := writeCacheKey(dir, p, key, files, version, fingerprint, sidecarExtra{BuildInputs: sc.BuildInputs, BuildConfig: buildConfig, IndexSHA256: digest}); err != nil {
		removeCachedIndex(dir, p)
		return false
	}
	return true
}
