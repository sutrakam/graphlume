//go:build unix

package hookrouter

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A settings file that is a device, a pipe or endless is not read.
func TestSettingsAreReadBounded(t *testing.T) {
	dir := t.TempDir()
	zero, fifo, big := filepath.Join(dir, "zero"), filepath.Join(dir, "fifo"), filepath.Join(dir, "big")
	if err := os.Symlink("/dev/zero", zero); err != nil {
		t.Skip()
	}
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip()
	}
	if err := os.WriteFile(big, []byte(strings.Repeat(" ", 9<<20)+"{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{zero, fifo, big} {
		done := make(chan Rules, 1)
		go func() { done <- LoadRules([]string{p}) }()
		select {
		case r := <-done:
			if !r.Unreadable {
				t.Errorf("%s was read", filepath.Base(p))
			}
		case <-time.After(60 * time.Second): // an unbounded read never returns; a loaded race run is only slow
			t.Fatalf("%s: still reading", filepath.Base(p))
		}
	}
}
