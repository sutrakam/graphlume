//go:build !windows

package multirepo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An estate file can sit in a checkout as a link to /dev/zero; reading it
// whole never ended. It is refused as not a regular file, and an oversized
// regular file is refused by size.
func TestReadEstateIsBounded(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "estate.yml")
	if err := os.Symlink("/dev/zero", link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := readEstate(link)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("readEstate(link to /dev/zero) = %v; want not a regular file", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("readEstate kept reading a link to /dev/zero")
	}

	big := filepath.Join(dir, "big.yml")
	if err := os.WriteFile(big, []byte(strings.Repeat("#\n", maxEstateBytes)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readEstate(big); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("readEstate(oversized) = %v; want a size error", err)
	}
}
