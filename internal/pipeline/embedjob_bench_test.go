package pipeline

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

// BenchmarkInitTimeToFirstAnswer is the wall time from a cold index to the
// first answer of `init --all` with semantic search on, over the synthetic
// Go module (GRAPHLUME_BENCH_GO_FILES files). "inline" is the old order:
// index, resolve and embed every symbol, then answer. "deferred" is the
// order init uses now: index and resolve, answer, and the embedding job
// writes the vectors afterwards (its time is reported as job-ms, outside
// the measured time). The difference is the embedding pass, which grows
// with the model: the test model is a 16-dimension one, so with the
// shipped model the gap is wider than measured here.
//
//	GRAPHLUME_BENCH_GO_FILES=500 go test ./internal/pipeline -run '^$' -bench BenchmarkInitTimeToFirstAnswer -benchtime 3x
func BenchmarkInitTimeToFirstAnswer(b *testing.B) {
	ctx := context.Background()
	files := syntheticGoModule(benchGoFiles())
	model := tinyModel(b)
	opts := EmbedOptions{Model: model, ModelSHA256: "sha-tiny"}

	for _, deferred := range []bool{false, true} {
		name := "inline"
		if deferred {
			name = "deferred"
		}
		b.Run(name, func(b *testing.B) {
			var job time.Duration
			for i := 0; i < b.N; i++ {
				h := newHarness(b, files)
				if _, err := Resolve(ctx, h.reg, h.runID, ResolveOptions{}); err != nil {
					b.Fatal(err)
				}
				if !deferred {
					if _, err := EmbedRun(ctx, h.reg, h.runID, opts); err != nil {
						b.Fatal(err)
					}
				}
				// The graph answers here.
				if _, err := h.reg.CurrentRun(ctx); err != nil {
					b.Fatal(err)
				}
				if deferred {
					b.StopTimer()
					began := time.Now()
					path := filepath.Join(b.TempDir(), semantic.JobFile)
					if p, err := RunEmbedJob(ctx, h.reg, opts, path, EmbedJobConfig{}); err != nil || !p.Finished() {
						b.Fatalf("embedding job: %+v, %v", p, err)
					}
					job += time.Since(began)
					b.StartTimer()
				}
			}
			if deferred {
				b.ReportMetric(float64(job.Milliseconds())/float64(b.N), "job-ms")
			}
		})
	}
}
