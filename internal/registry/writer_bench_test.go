package registry

import (
	"path/filepath"
	"testing"
)

// BenchmarkWriterSink times only the row inserts of one indexing pass (files,
// symbols, edges and the final flush) on an on-disk WAL store, leaving out
// BeginRun and CommitRun. It is the number a change to the per-row insert path
// is judged by; sink-ms/op is the one to read.
func BenchmarkWriterSink(b *testing.B) {
	var sink float64
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		db := openDiskStore(b, filepath.Join(b.TempDir(), "index.db"))
		r := New(db)
		b.StartTimer()

		p := writeBenchRun(b, r)
		sink += float64((p.symbols + p.edges).Milliseconds())

		b.StopTimer()
		_ = db.Close()
		b.StartTimer()
	}
	b.ReportMetric(sink/float64(b.N), "sink-ms/op")
}
