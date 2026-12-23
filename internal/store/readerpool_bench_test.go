package store

import (
	"context"
	"fmt"
	"sync"
	"testing"
)

// BenchmarkReaderPoolBurst is an MCP client's fan-out: bursts of as many
// concurrent reads as the pool allows, each burst after the last finished,
// with the reader pool's idle limit at 4 (today) and at the open limit.
// closed/op is how many connections each burst's end closed.
func BenchmarkReaderPoolBurst(b *testing.B) {
	ctx := context.Background()
	path := migratedFile(b)
	for _, idle := range []int{4, 8} {
		b.Run(fmt.Sprintf("idle=%d", idle), func(b *testing.B) {
			db, err := Open(ctx, Options{Path: path})
			if err != nil {
				b.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			open := maxOpenConns(Options{Path: path})
			db.SetMaxIdleConns(min(idle, open))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				var wg sync.WaitGroup
				for g := 0; g < open; g++ {
					wg.Add(1)
					go func() {
						defer wg.Done()
						var n int
						if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master`).Scan(&n); err != nil {
							b.Error(err)
						}
					}()
				}
				wg.Wait()
			}
			b.StopTimer()
			b.ReportMetric(float64(db.Stats().MaxIdleClosed)/float64(b.N), "closed/op")
		})
	}
}
