//go:build !windows

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A committed .graphlume.yml that links to /dev/zero reports size 0, so the
// size check passed and the read grew until the process ran out of memory, on
// every command. It must be refused as not a regular file, promptly.
func TestLoadRepoConfigRefusesLinkToDevice(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, RepoConfigName)
	if err := os.Symlink("/dev/zero", path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := loadRepoConfig(path)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("loadRepoConfig(link to /dev/zero) = %v; want not a regular file", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("loadRepoConfig kept reading a link to /dev/zero")
	}
}
