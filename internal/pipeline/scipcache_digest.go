package pipeline

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

// A compiler index is imported as proof: its edges are stored exact. The
// sidecar beside it records the index's SHA-256 (cacheSidecar.SHA256) when
// the index is written by an indexer run, adopted from a pulled artifact, or
// built in CI (the Action uploads the sidecar with the index, inside the zip
// whose digest `scip pull` checks). Every path that imports a cached or pulled
// index checks the file against that digest first, and discards a file that
// does not match: same size is not same index.
//
// The digest is not a signature. Whoever can replace the index in the cache
// directory can rewrite its sidecar too; what the digest closes is an index
// changed or replaced on its own after it was recorded (another tool, a
// partial copy, a hand edit, a planted file), which the size alone let through.
//
// A sidecar an older binary wrote has no digest. Its index is accepted on key
// and size exactly as before and its digest is recorded at that moment, so an
// upgrade rebuilds nothing and every import after the first is verified. Making
// such a sidecar invalid would re-run every project's indexer once for every
// user (minutes each on a large repository) and gain nothing against someone
// who can write the cache, who could write a digest as easily.

// indexState is what checking an index file against its sidecar found.
type indexState int

const (
	// indexAbsent: missing, not a regular file, empty, or not the recorded size.
	indexAbsent indexState = iota
	// indexVerified: the file's SHA-256 is the one the sidecar records.
	indexVerified
	// indexUnverified: the sidecar predates digests; the size matches.
	indexUnverified
	// indexTampered: the sidecar records a SHA-256 and the file has another.
	indexTampered
)

var errIndexNotRegular = errors.New("not a regular file")

// indexSHA256 is the SHA-256 of the regular file at path and the number of
// bytes hashed. A link is refused (Lstat), and the handle opened is checked to
// be the file that was stat'ed.
func indexSHA256(path string) (digest string, size int64, err error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return "", 0, err
	}
	if !fi.Mode().IsRegular() {
		return "", 0, errIndexNotRegular
	}
	f, err := os.Open(path) //nolint:gosec // G304: an index under the compiler cache directory, checked to be a regular file
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = f.Close() }()
	ofi, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	if !os.SameFile(fi, ofi) {
		return "", 0, fmt.Errorf("%s was replaced while it was opened", path)
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// checkIndexFile checks the index at path against sc. digest is the file's
// SHA-256 when it was read.
func checkIndexFile(path string, sc cacheSidecar) (state indexState, digest string) {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 || fi.Size() != sc.Size {
		return indexAbsent, ""
	}
	digest, n, err := indexSHA256(path)
	if err != nil {
		return indexAbsent, ""
	}
	switch {
	case sc.SHA256 == "":
		if n != sc.Size {
			return indexAbsent, ""
		}
		return indexUnverified, digest
	case !strings.EqualFold(digest, sc.SHA256) || n != sc.Size:
		return indexTampered, digest
	}
	return indexVerified, digest
}

// stampIndexDigest records digest in the sidecar at keyPath, which sc was
// read from, keeping everything else it records.
func stampIndexDigest(keyPath string, sc cacheSidecar, digest string) error {
	sc.SHA256 = digest
	raw, err := json.Marshal(sc)
	if err != nil {
		return err
	}
	return os.WriteFile(keyPath, raw, 0o600)
}

// discardPulled removes a pulled index and its sidecar.
func discardPulled(keyPath string) {
	_ = os.Remove(pulledIndexFor(keyPath))
	_ = os.Remove(keyPath)
}

// reuseCachedIndex reports whether the index cached for p was written under
// key and is still the file that was written. An index whose bytes are not the
// ones its sidecar records is removed with its sidecar, so it is never
// imported, and the indexer runs again. An index whose sidecar predates
// digests is accepted on key and size, and its digest is recorded.
func reuseCachedIndex(dir string, p indexer.Project, key string, log *slog.Logger) bool {
	keyPath := sidecarPath(dir, p)
	sc, ok := readSidecar(keyPath)
	if !ok || sc.Key != key {
		return false
	}
	state, digest := checkIndexFile(indexPath(dir, p), sc)
	switch state {
	case indexVerified:
		return true
	case indexUnverified:
		if err := stampIndexDigest(keyPath, sc, digest); err != nil && log != nil {
			log.Warn("could not record the SHA-256 of the cached compiler index", "index", indexPath(dir, p), "error", err)
		}
		return true
	case indexTampered:
		removeCachedIndex(dir, p)
		if log != nil {
			log.Warn("discarded a cached compiler index whose SHA-256 is not the one its sidecar records; it was changed after it was written and is not imported, and the indexer runs again",
				"index", indexPath(dir, p), "recorded", sc.SHA256, "found", digest)
		}
	}
	return false
}

// copyIndexHashed copies src to dst (by a temporary file and a rename) and
// returns the SHA-256 and size of the bytes it wrote.
func copyIndexHashed(src, dst string) (digest string, size int64, err error) {
	in, err := os.Open(src) //nolint:gosec // G304: a pulled index under the compiler cache directory, checked to be a regular file
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = in.Close() }()
	if fi, err := in.Stat(); err != nil || !fi.Mode().IsRegular() {
		return "", 0, errIndexNotRegular
	}
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) //nolint:gosec // G304: a name derived from the project under the compiler cache directory
	if err != nil {
		return "", 0, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), in)
	if err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return "", 0, err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", 0, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", 0, fmt.Errorf("adopt pulled index: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// logDiscardedPulled reports a pulled index refused for its digest.
func logDiscardedPulled(log *slog.Logger, keyPath, recorded, found string) {
	if log == nil {
		return
	}
	log.Warn("discarded a pulled compiler index whose SHA-256 is not the one its sidecar records; it is not imported or adopted, and the indexer runs instead ('graphlume scip pull' fetches it again)",
		"index", filepath.Base(pulledIndexFor(keyPath)), "recorded", recorded, "found", found)
}
