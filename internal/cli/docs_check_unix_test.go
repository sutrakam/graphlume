//go:build !windows

package cli

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A document the index listed and that is a FIFO by the time docs check runs
// hung the command on the open: no writer ever comes.
func TestReadDocHeadNeverBlocksOnAFIFO(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(root, "fifo.md"), 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan error, 1)
	go func() { _, err := readDocHead(root, "fifo.md", 100); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a FIFO was read as a document")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reading a FIFO blocked")
	}
}
