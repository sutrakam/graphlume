//go:build unix

package cli

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// `graphlume outline` reads its file with os.ReadFile, a blocking open: on a
// FIFO it never returns (the MCP outline/skeleton tools open with O_NONBLOCK
// and refuse it). See the edge findings.
func TestEdgeOutlineOfAFIFODoesNotBlock(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	fifo := filepath.Join(root, "pipe.go")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	t.Cleanup(func() { // release a blocked reader so the package's other tests run
		if f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = f.Close()
		}
	})
	done := make(chan error, 1)
	go func() {
		_, err := run(t, root, "outline", "pipe.go")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("outline of a FIFO succeeded")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("outline of a FIFO named pipe.go is blocked in open(2)")
	}
}
