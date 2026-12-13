package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/parse"
)

// treeHoldingParsers stands in for a grammar whose trees stay in a pool until
// the pipeline drains it: every parse keeps 3 bytes per source byte until
// DrainPools, and returns a small result.
type treeHoldingParsers struct {
	parse.Registry
	pool *treePool
}

type treePool struct {
	mu    sync.Mutex
	trees [][]byte
}

func (p *treePool) hold(n int) {
	b := make([]byte, n)
	for i := 0; i < len(b); i += 4096 {
		b[i] = 1
	}
	p.mu.Lock()
	p.trees = append(p.trees, b)
	p.mu.Unlock()
}

func (r treeHoldingParsers) DrainPools() {
	r.pool.mu.Lock()
	r.pool.trees = nil
	r.pool.mu.Unlock()
}

func (r treeHoldingParsers) ForFile(path string) parse.Parser {
	return treeHolder{r.Registry.ForFile(path), r.pool}
}

func (r treeHoldingParsers) ForLanguage(lang string) parse.Parser {
	return treeHolder{r.Registry.ForLanguage(lang), r.pool}
}

type treeHolder struct {
	parse.Parser
	pool *treePool
}

func (h treeHolder) Parse(ctx context.Context, path string, src []byte) (*parse.Result, error) {
	h.pool.hold(3 * len(src))
	return &parse.Result{Language: h.Language(), Status: parse.StatusOK}, nil
}

// TestParseChunksBoundMemory: parse state is released per 20 MB chunk of
// source, so the heap high-water mark of a 300 MB tree stays under 400 MB and
// no chunk holds more than ParseChunkBytes (plus the file that closed it).
func TestParseChunksBoundMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("writes a 300 MB tree")
	}
	root := t.TempDir()
	const files, size = 1500, 200 << 10
	body := "package p\n// " + strings.Repeat("x", size-len("package p\n// ")-1) + "\n"
	for i := 0; i < files; i++ {
		p := filepath.Join(root, fmt.Sprintf("d%02d", i%30), fmt.Sprintf("f%04d.go", i))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	defer debug.SetGCPercent(debug.SetGCPercent(20))

	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	// The heap is the process's: what earlier tests left is collected and
	// the rise from there is what this run holds.
	runtime.GC()
	metrics.Read(sample)
	base := sample[0].Value.Uint64()
	var peak atomic.Uint64
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			metrics.Read(sample)
			if v := sample[0].Value.Uint64(); v > peak.Load() {
				peak.Store(v)
			}
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()

	pool := &treePool{}
	stats, err := runnerFor(t, root, Options{Workers: 8, DrainThresholdBytes: 1 << 40, // only the chunk barrier releases trees
		Parsers: treeHoldingParsers{parse.NewRegistry(), pool}}).Run(context.Background(), &writerSink{})
	close(stop)
	<-done
	if err != nil {
		t.Fatal(err)
	}
	if stats.FilesIndexed != files {
		t.Fatalf("indexed %d files, want %d", stats.FilesIndexed, files)
	}
	if got := peak.Load() - min(base, peak.Load()); got > 400<<20 {
		t.Errorf("heap high-water mark %d MB above the %d MB it started at, want under 400 MB", got>>20, base>>20)
	}
	if stats.ParseChunks < 300<<20/ParseChunkBytes {
		t.Errorf("%d parse chunks, want at least %d", stats.ParseChunks, 300<<20/ParseChunkBytes)
	}
	if stats.MaxChunkBytes > ParseChunkBytes+size {
		t.Errorf("largest chunk %d bytes, want at most %d", stats.MaxChunkBytes, ParseChunkBytes+size)
	}
}
