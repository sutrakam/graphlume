package cli

import (
	"bytes"
	stdctx "context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/metrics"
	"github.com/satyendrakumarsingh/graphlume/internal/export"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// streamProbeExporter writes size bytes in small chunks. While writing it
// looks in dir for the export's temp file: an exporter that streams reaches
// disk before Write returns, one buffered to memory does not. failAfter > 0
// makes Write fail once that many bytes have gone out.
type streamProbeExporter struct {
	dir        string
	size       int
	failAfter  int
	sawTempLen int64
}

func (e *streamProbeExporter) Format() export.Format { return export.FormatDOT }
func (e *streamProbeExporter) Lossy() string         { return "" }
func (e *streamProbeExporter) Counts(metrics.Graph) (int, int) {
	return 0, 0
}

func (e *streamProbeExporter) Write(_ stdctx.Context, w io.Writer, _ metrics.Graph) error {
	chunk := bytes.Repeat([]byte("x"), 1024)
	for written := 0; written < e.size; written += len(chunk) {
		if e.failAfter > 0 && written >= e.failAfter {
			return errors.New("exporter failed mid-stream")
		}
		if _, err := w.Write(chunk); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(e.dir)
	if err != nil {
		return err
	}
	for _, ent := range entries {
		if strings.Contains(ent.Name(), ".tmp-") {
			info, err := ent.Info()
			if err != nil {
				return err
			}
			e.sawTempLen = info.Size()
		}
	}
	return nil
}

// TestExportStreamsAndIsAtomic pins PX13: an --out export goes to disk as it
// is produced (through a bounded buffer, not the whole artifact in memory),
// and a failure part-way leaves the previous artifact untouched with no temp
// file beside it.
func TestExportStreamsAndIsAtomic(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "graph.dot")
	g := metrics.NewGraph([]metrics.Node{{Key: "a/x.go:One", Kind: model.KindFunction}}, nil)

	const size = 512 * 1024
	ok := &streamProbeExporter{dir: dir, size: size}
	if err := emitExport(stdctx.Background(), ok, g, io.Discard, io.Discard, target); err != nil {
		t.Fatalf("emitExport: %v", err)
	}
	if ok.sawTempLen < size-exportBufferSize {
		t.Errorf("temp file held %d bytes while the exporter ran; want at least %d (the export is buffered in memory, not streamed)",
			ok.sawTempLen, size-exportBufferSize)
	}
	body, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if len(body) != size {
		t.Fatalf("artifact is %d bytes, want %d", len(body), size)
	}

	bad := &streamProbeExporter{dir: dir, size: size, failAfter: 300 * 1024}
	if err := emitExport(stdctx.Background(), bad, g, io.Discard, io.Discard, target); err == nil {
		t.Fatal("want an error from a failing exporter")
	}
	after, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile after failure: %v", err)
	}
	if !bytes.Equal(after, body) {
		t.Errorf("a failed export changed the previous artifact (%d bytes, want %d)", len(after), len(body))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("directory holds %v, want only graph.dot (a temp file leaked)", names)
	}
}

// BenchmarkExportLarge measures the memory an --out export of a large graph
// costs. With streaming, allocations no longer include a copy of the artifact.
func BenchmarkExportLarge(b *testing.B) {
	const n = 20000
	nodes := make([]metrics.Node, 0, n)
	edges := make([]metrics.Edge, 0, n)
	for i := range n {
		nodes = append(nodes, metrics.Node{Key: fmt.Sprintf("pkg%d/f.go:Fn%d", i%100, i), Kind: model.KindFunction})
		if i > 0 {
			edges = append(edges, metrics.Edge{
				From: nodes[i-1].Key, To: nodes[i].Key,
				Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
			})
		}
	}
	g := metrics.NewGraph(nodes, edges)
	ex, err := export.ForFormat(export.FormatGraphML)
	if err != nil {
		b.Fatalf("ForFormat: %v", err)
	}
	target := filepath.Join(b.TempDir(), "graph.graphml")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := emitExport(stdctx.Background(), ex, g, io.Discard, io.Discard, target); err != nil {
			b.Fatalf("emitExport: %v", err)
		}
	}
}
