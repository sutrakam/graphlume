//go:build windows

package fs

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDirChangeTimesOnWindows(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := dirChangeTimes(dir)
	got, ok := m["a.go"]
	if !ok {
		t.Fatalf("no change time for a.go in %v", m)
	}
	if d := time.Since(time.Unix(got, 0)); d < -time.Minute || d > time.Minute {
		t.Errorf("change time %v is not now", time.Unix(got, 0))
	}
}
