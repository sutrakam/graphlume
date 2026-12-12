package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var pprofSink [][]byte

// TestPprofHeapPeak: --pprof heap-peak writes the heap profile taken when the
// live heap was at its largest, not at the end of the command, and says how
// large that was.
func TestPprofHeapPeak(t *testing.T) {
	path := filepath.Join(t.TempDir(), "peak.pprof")
	if err := startPprof("heap-peak", path); err != nil {
		t.Fatal(err)
	}
	// Grow the heap well past where it started, hold it long enough for a
	// sample, then let it go: the end of the command is far below the peak.
	for range 64 {
		pprofSink = append(pprofSink, make([]byte, 1<<20))
	}
	runtime.GC()
	deadline := time.Now().Add(5 * time.Second)
	for heapPeakBytes() < 64<<20 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	pprofSink = nil
	runtime.GC()
	peak := heapPeakBytes()
	got, err := stopPprof()
	if err != nil {
		t.Fatal(err)
	}
	if got != path {
		t.Fatalf("written to %q, want %q", got, path)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Size() == 0 {
		t.Fatalf("no profile at %s: %v", path, err)
	}
	if peak < 64<<20 {
		t.Fatalf("peak live heap %d bytes, want at least 64 MiB", peak)
	}
	if pprofDefaultPath("heap-peak") != "graphlume-heap-peak.pprof" {
		t.Fatalf("default path %q", pprofDefaultPath("heap-peak"))
	}
}

func TestPprofUnknownKindNamesHeapPeak(t *testing.T) {
	err := startPprof("nope", filepath.Join(t.TempDir(), "x"))
	if err == nil || !strings.Contains(err.Error(), "heap-peak") {
		t.Fatalf("err = %v, want it to list heap-peak", err)
	}
}
