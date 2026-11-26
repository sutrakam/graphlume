package dx

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
)

// SnapshotManifest describes a compressed warm index database artifact.
type SnapshotManifest struct {
	SHA256        string `json:"sha256"`
	GitRevision   string `json:"git_revision"`
	SchemaVersion int    `json:"schema_version"`
	TimestampUnix int64  `json:"timestamp_unix"`
	ByteSize      int64  `json:"byte_size"`
}

// PackSnapshot compresses dbPath into outGzPath and generates a SnapshotManifest.
func PackSnapshot(dbPath, outGzPath string, gitSHA string, schemaVersion int) (*SnapshotManifest, error) {
	in, err := os.Open(dbPath)
	if err != nil {
		return nil, fmt.Errorf("open source db %s: %w", dbPath, err)
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(outGzPath), 0755); err != nil {
		return nil, fmt.Errorf("create output dir: %w", err)
	}

	out, err := os.Create(outGzPath)
	if err != nil {
		return nil, fmt.Errorf("create snapshot file %s: %w", outGzPath, err)
	}
	defer out.Close()

	hasher := sha256.New()
	multiWriter := io.MultiWriter(out, hasher)
	gzWriter := gzip.NewWriter(multiWriter)

	written, err := io.Copy(gzWriter, in)
	if err != nil {
		return nil, fmt.Errorf("compress db: %w", err)
	}
	if err := gzWriter.Close(); err != nil {
		return nil, fmt.Errorf("flush gzip: %w", err)
	}

	sum := hex.EncodeToString(hasher.Sum(nil))
	manifest := &SnapshotManifest{
		SHA256:        sum,
		GitRevision:   gitSHA,
		SchemaVersion: schemaVersion,
		TimestampUnix: time.Now().Unix(),
		ByteSize:      written,
	}

	manifestPath := outGzPath + ".manifest.json"
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal manifest: %w", err)
	}
	if err := os.WriteFile(manifestPath, manifestBytes, 0644); err != nil {
		return nil, fmt.Errorf("write manifest: %w", err)
	}

	return manifest, nil
}

// PullSnapshot verifies the SHA256 checksum, decompresses gzPath to a temporary file,
// checks integrity, and performs an atomic rename under file lock to targetDBPath.
func PullSnapshot(gzPath, targetDBPath string, expectedSHA string) error {
	gzFile, err := os.Open(gzPath)
	if err != nil {
		return fmt.Errorf("open snapshot file: %w", err)
	}
	defer gzFile.Close()

	// Verify SHA-256 before extraction
	hasher := sha256.New()
	if _, err := io.Copy(hasher, gzFile); err != nil {
		return fmt.Errorf("hash snapshot: %w", err)
	}
	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if expectedSHA != "" && !stringsEqualFold(actualSHA, expectedSHA) {
		return fmt.Errorf("sha256 mismatch: expected %s, got %s", expectedSHA, actualSHA)
	}

	// Rewind
	if _, err := gzFile.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("seek snapshot: %w", err)
	}

	gzReader, err := gzip.NewReader(gzFile)
	if err != nil {
		return fmt.Errorf("create gzip reader: %w", err)
	}
	defer gzReader.Close()

	if err := os.MkdirAll(filepath.Dir(targetDBPath), 0755); err != nil {
		return fmt.Errorf("create target dir: %w", err)
	}

	// Decompress into temp file
	tmpPath := fmt.Sprintf("%s.tmp.%d", targetDBPath, os.Getpid())
	tmpFile, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return fmt.Errorf("create temp db: %w", err)
	}

	_, copyErr := io.Copy(tmpFile, gzReader)
	closeErr := tmpFile.Close()
	if copyErr != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("decompress snapshot payload: %w", copyErr)
	}
	if closeErr != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("close temp db: %w", closeErr)
	}

	// Quick check: verify SQLite magic header ("SQLite format 3\x00")
	header := make([]byte, 16)
	checkFile, err := os.Open(tmpPath)
	if err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("verify temp db: %w", err)
	}
	_, err = io.ReadFull(checkFile, header)
	checkFile.Close()
	if err != nil || !bytes.HasPrefix(header, []byte("SQLite format 3\x00")) {
		os.Remove(tmpPath)
		return errors.New("corrupt snapshot: missing valid SQLite header")
	}

	// Acquire lock and atomic rename
	lockPath := targetDBPath + ".lock"
	fileLock, err := fs.TryLock(lockPath)
	if err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("acquire lock %s: %w", lockPath, err)
	}
	defer fileLock.Unlock()

	if err := os.Rename(tmpPath, targetDBPath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("atomic rename into %s: %w", targetDBPath, err)
	}

	return nil
}

func stringsEqualFold(s1, s2 string) bool {
	if len(s1) != len(s2) {
		return false
	}
	for i := 0; i < len(s1); i++ {
		c1, c2 := s1[i], s2[i]
		if c1 >= 'A' && c1 <= 'Z' {
			c1 += 'a' - 'A'
		}
		if c2 >= 'A' && c2 <= 'Z' {
			c2 += 'a' - 'A'
		}
		if c1 != c2 {
			return false
		}
	}
	return true
}
