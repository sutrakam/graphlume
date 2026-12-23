//go:build unix

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// `graphlume trace-lookup <file>` opened its argument with a blocking open:
// on a FIFO with no writer it never returned. A non-regular file is refused
// without blocking.
func TestTraceLookupOfAFIFODoesNotBlock(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	fifo := filepath.Join(t.TempDir(), "trace.log")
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
		_, err := run(t, root, "trace-lookup", fifo)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("trace-lookup of a FIFO: want a not-a-regular-file refusal, got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("trace-lookup of a FIFO is blocked in open(2)")
	}
}

func TestTraceLookupRefusesADirectory(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	_, err := run(t, root, "trace-lookup", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("trace-lookup of a directory: want a not-a-regular-file refusal, got %v", err)
	}
}
