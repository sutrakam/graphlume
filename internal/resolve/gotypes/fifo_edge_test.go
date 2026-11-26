//go:build unix

package gotypes

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A FIFO named like a Go source file must not freeze the type checker.
// go/build's MatchFile opens every *.go entry of a package directory with a
// blocking open(2); on a FIFO with no writer that open never returns, and
// neither does `graphlume resolve` (nor the context deadline, which cannot
// interrupt a blocked syscall). See the edge findings.
func TestEdgeFIFONamedGoDoesNotFreezeCheck(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		"go.mod": "module example.com/f\n\ngo 1.22\n",
		"a.go":   "package f\n\nfunc A() int { return 1 }\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fifo := filepath.Join(root, "pipe.go")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	// Whatever happens, release a blocked reader so the test binary can exit.
	t.Cleanup(func() {
		if f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = f.Close()
		}
	})

	done := make(chan error, 1)
	go func() {
		_, err := Check(context.Background(), Options{Root: root, Timeout: 5 * time.Second})
		done <- err
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("gotypes.Check is blocked opening a FIFO named pipe.go (resolve freezes forever)")
	}
}
