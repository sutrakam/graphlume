package cli

import (
	stdctx "context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompactRefusesLowSpace(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "index.db")
	if err := os.WriteFile(db, make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	old := freeDiskBytes
	t.Cleanup(func() { freeDiskBytes = old })

	freeDiskBytes = func(string) (uint64, error) { return 100, nil }
	checks := compactIndex(stdctx.Background(), nil, nil, db)
	if len(checks) != 1 || checks[0].Status != "fail" || !strings.Contains(checks[0].Detail, "not enough free disk space") {
		t.Fatalf("want a refusal, got %+v", checks)
	}
	if fi, _ := os.Stat(db); fi.Size() != 4096 {
		t.Fatal("index was touched")
	}

	freeDiskBytes = func(string) (uint64, error) { return 1 << 30, nil }
	if err := checkCompactSpace(db); err != nil {
		t.Fatalf("enough space must pass: %v", err)
	}
}
