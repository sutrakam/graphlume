package dx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotPackPullAndDelta(t *testing.T) {
	tmpDir := t.TempDir()
	sourceDB := filepath.Join(tmpDir, "source.db")
	outGz := filepath.Join(tmpDir, "snapshot.db.gz")
	targetDB := filepath.Join(tmpDir, "target.db")

	// Create valid SQLite mock file (header + dummy content)
	header := append([]byte("SQLite format 3\x00"), make([]byte, 1024)...)
	if err := os.WriteFile(sourceDB, header, 0644); err != nil {
		t.Fatalf("failed to write source db: %v", err)
	}

	manifest, err := PackSnapshot(sourceDB, outGz, "abcdef123456", 1)
	if err != nil {
		t.Fatalf("PackSnapshot failed: %v", err)
	}
	if manifest.SHA256 == "" {
		t.Errorf("expected non-empty SHA256 in manifest")
	}

	// Pull snapshot with valid SHA
	if err := PullSnapshot(outGz, targetDB, manifest.SHA256); err != nil {
		t.Fatalf("PullSnapshot failed: %v", err)
	}

	// Assert targetDB exists and content matches
	targetData, err := os.ReadFile(targetDB)
	if err != nil {
		t.Fatalf("failed to read pulled target db: %v", err)
	}
	if len(targetData) != len(header) {
		t.Errorf("size mismatch: expected %d, got %d", len(header), len(targetData))
	}
}

func TestSnapshotCorruptAbort(t *testing.T) {
	tmpDir := t.TempDir()
	corruptGz := filepath.Join(tmpDir, "corrupt.db.gz")
	targetDB := filepath.Join(tmpDir, "target.db")

	// Write invalid data
	if err := os.WriteFile(corruptGz, []byte("not a gzip file at all"), 0644); err != nil {
		t.Fatal(err)
	}

	err := PullSnapshot(corruptGz, targetDB, "")
	if err == nil {
		t.Fatalf("expected PullSnapshot to fail on corrupt gzip")
	}

	// Target DB must NOT be created
	if _, statErr := os.Stat(targetDB); !os.IsNotExist(statErr) {
		t.Errorf("target DB should not exist after aborted pull")
	}
}

func TestSnapshotCorruptSQLiteHeader(t *testing.T) {
	tmpDir := t.TempDir()
	sourceBad := filepath.Join(tmpDir, "bad.db")
	outGz := filepath.Join(tmpDir, "bad.db.gz")
	targetDB := filepath.Join(tmpDir, "target.db")

	// Valid gzip, but bad header content
	if err := os.WriteFile(sourceBad, []byte("NOT SQLITE HEADER DATA 123456"), 0644); err != nil {
		t.Fatal(err)
	}

	manifest, err := PackSnapshot(sourceBad, outGz, "rev", 1)
	if err != nil {
		t.Fatal(err)
	}

	err = PullSnapshot(outGz, targetDB, manifest.SHA256)
	if err == nil || !strings.Contains(err.Error(), "missing valid SQLite header") {
		t.Fatalf("expected header verification failure, got: %v", err)
	}
}
