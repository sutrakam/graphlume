package check

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/captest"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

var (
	writeOnce  sync.Once
	writeReg   *registry.Registry
	writeRunID int64
	writeDir   string
)

// syntheticWriteRegistry is a second on-disk copy of the 100k-symbol index,
// for the benchmarks that write to it, so the copy the policy benchmarks read
// stays as built. TestMain removes its directory.
func syntheticWriteRegistry(b *testing.B) (*registry.Registry, int64) {
	b.Helper()
	writeOnce.Do(func() {
		dir, err := os.MkdirTemp("", "graphlume-rollup-bench-")
		if err != nil {
			b.Fatal(err)
		}
		writeDir = dir
		spec := captest.DefaultSyntheticSpec()
		spec.Path = filepath.Join(dir, "index.db")
		deps, runID, _ := captest.BuildSynthetic(b, spec)
		reg, ok := deps.Registry.(*registry.Registry)
		if !ok {
			b.Fatal("the synthetic fixture did not return the real registry")
		}
		writeReg, writeRunID = reg, runID
	})
	if writeReg == nil {
		b.Fatal("the on-disk synthetic fixture for writes failed to build in an earlier benchmark")
	}
	return writeReg, writeRunID
}

// BenchmarkRollupWrite100kSymbolsOnDisk is what keeping the file rollups (and,
// from schema v6, the dependency summaries) costs a writer on the 100k-symbol
// index stored on disk. full_rebuild is RefreshFileRollup, which resolve and
// CommitRun pay. one_file_refresh replaces one small file and brings the
// rollups up to date, as an incremental index of a one-file edit does; the
// file touches three files of a thousand, so the update is the scoped one.
func BenchmarkRollupWrite100kSymbolsOnDisk(b *testing.B) {
	reg, run := syntheticWriteRegistry(b)
	ctx := context.Background()
	b.Run("full_rebuild", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if err := reg.RefreshFileRollup(ctx, run); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("one_file_refresh", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if err := replaceProbe(ctx, reg, run, i); err != nil {
				b.Fatal(err)
			}
			full, err := reg.UpdateFileRollup(ctx, run)
			if err != nil {
				b.Fatal(err)
			}
			if full {
				b.Fatal("a one-file change rewrote the whole rollup; this benchmark measures the scoped update")
			}
		}
	})
}

// replaceProbe writes probe/probe.go: two definitions, one calling the other
// and one definition elsewhere, the other referencing a third, so the update
// touches the probe and two files of the index. i varies the content.
func replaceProbe(ctx context.Context, reg *registry.Registry, run int64, i int) error {
	const path = "probe/probe.go"
	def := func(id int64, name string, line int) model.Symbol {
		return model.Symbol{ID: id, Kind: model.KindFunction, Name: name, FQN: path + ":" + name,
			Range: model.Range{Start: model.Position{Line: line}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
	}
	at := func(line int) model.Evidence {
		return model.Evidence{FilePath: path, Range: model.Range{Start: model.Position{Line: line}}, Source: model.SourceSourceCode}
	}
	syms := []model.Symbol{def(-1, "Probe", 3), def(-2, "probeHelper", 9+i%2)}
	edges := []model.Edge{
		{SrcID: -1, DstID: -2, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh, Evidence: at(4)},
		{SrcID: -1, DstID: 4242, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh, Evidence: at(5)},
		{SrcID: -2, DstID: 777, Kind: model.EdgeReferences, Confidence: model.ConfidenceMedium, Evidence: at(10)},
	}
	return reg.ReplaceFile(ctx, run, &model.File{Path: path, Language: "go", ContentHash: fmt.Sprintf("probe-%d", i)},
		syms, edges, registry.AllowCommittedRun())
}
