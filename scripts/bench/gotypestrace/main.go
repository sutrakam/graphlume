// Command gotypestrace measures where gotypes.Check spends its time on a
// repository: the whole check, and the part spent loading dependencies and
// the standard library from source, which an export-data cache would save.
//
//	go run ./scripts/bench/gotypestrace -root /path/to/repo -runs 3
//
// One JSON line per run. It reads the repository and writes nothing.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/resolve/gotypes"
)

func main() {
	root := flag.String("root", ".", "repository root")
	runs := flag.Int("runs", 1, "how many runs")
	flag.Parse()
	for i := 0; i < *runs; i++ {
		res, err := gotypes.Check(context.Background(), gotypes.Options{Root: *root, Timeout: 10 * time.Minute})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		s := res.Stats
		share := 0.0
		if s.Elapsed > 0 {
			share = float64(s.DepTime) / float64(s.Elapsed)
		}
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
			"run": i + 1, "elapsed_ms": s.Elapsed.Milliseconds(), "dep_ms": s.DepTime.Milliseconds(),
			"dep_share": fmt.Sprintf("%.2f", share), "packages": s.Packages, "dependencies": s.Dependencies,
			"peak_heap_mb": s.PeakHeapMB,
		})
	}
}
