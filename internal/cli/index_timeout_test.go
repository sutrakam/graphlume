package cli

import (
	"strings"
	"testing"
)

func TestIndexTimeoutExitsOperational(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	_, err := run(t, root, "index", "--timeout", "1ns")
	if err == nil {
		t.Fatal("index --timeout 1ns succeeded; want it stopped by the timeout")
	}
	if got := exitFor(err, false); got != exitCodeOperational {
		t.Errorf("exit %d, want %d: %v", got, exitCodeOperational, err)
	}
	if got := exitFor(err, true); got != 1 {
		t.Errorf("--exit-codes legacy: exit %d, want 1", got)
	}
	if !strings.Contains(err.Error(), "--timeout 1ns") {
		t.Errorf("error %q does not name the timeout", err)
	}
}

func TestIndexTimeoutRefusesANegativeDuration(t *testing.T) {
	parallelTest(t)
	_, err := run(t, isolate(t), "index", "--timeout", "-1s")
	if err == nil || exitFor(err, false) != exitCodeUsage {
		t.Fatalf("index --timeout -1s: %v (exit %d), want a usage error", err, exitFor(err, false))
	}
}

func TestIndexWithinItsTimeoutSucceeds(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	if out, err := run(t, root, "index", "--timeout", "10m"); err != nil {
		t.Fatalf("index --timeout 10m: %v\n%s", err, out)
	}
}
