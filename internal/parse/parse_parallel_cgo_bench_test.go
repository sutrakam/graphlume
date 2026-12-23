//go:build cgo_parser

package parse

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
)

// BenchmarkParseParallel measures how C-runtime parse throughput scales with
// the number of goroutines parsing at once. Every parse goes through the
// binding's pointer registry (a Save, a Restore per input read and an Unref),
// so a registry guarded by one lock shows up here as throughput that stops
// growing with the goroutine count.
//
// One iteration is a fixed batch of parses split evenly across the
// goroutines; the reported parses/s is comparable across sub-benchmarks.
//
//	go test -tags cgo_parser -run '^$' -bench BenchmarkParseParallel ./internal/parse/
func BenchmarkParseParallel(b *testing.B) {
	be, err := CGOBackend()
	if err != nil {
		b.Fatal(err)
	}
	src, err := os.ReadFile("backend.go")
	if err != nil {
		b.Fatal(err)
	}
	const batch = 64
	ctx := context.Background()
	for _, workers := range []int{1, 4, 8} {
		b.Run(fmt.Sprintf("goroutines=%d", workers), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				var wg sync.WaitGroup
				for w := range workers {
					wg.Add(1)
					go func() {
						defer wg.Done()
						for i := w; i < batch; i += workers {
							if _, err := be.Facts(ctx, "go", src); err != nil {
								b.Error(err)
								return
							}
						}
					}()
				}
				wg.Wait()
			}
			b.ReportMetric(float64(b.N*batch)/b.Elapsed().Seconds(), "parses/s")
		})
	}
}
