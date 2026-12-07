//go:build unix

package security

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestReadRegularFileRefusesWhatItCannotBoundOrMayBlockOn(t *testing.T) {
	dir := t.TempDir()
	small := filepath.Join(dir, "go.mod")
	if err := os.WriteFile(small, []byte("module x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadRegularFile(small, 64); err != nil || string(b) != "module x\n" {
		t.Fatalf("small file: %q, %v", b, err)
	}
	if b, err := ReadRegularFile(small, 9); err != nil || len(b) != 9 {
		t.Fatalf("file exactly at the cap: %d bytes, %v", len(b), err)
	}
	if _, err := ReadRegularFile(small, 8); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("file over the cap: %v, want ErrTooLarge", err)
	}
	if _, err := ReadRegularFile(dir, 64); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("directory: %v, want ErrNotRegular", err)
	}

	fifo := filepath.Join(dir, "pyproject.toml")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan error, 1)
	go func() { _, err := ReadRegularFile(fifo, 64); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrNotRegular) {
			t.Fatalf("FIFO: %v, want ErrNotRegular", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ReadRegularFile blocked on a FIFO with no writer")
	}
}
