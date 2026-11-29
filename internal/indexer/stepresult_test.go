package indexer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// OnStepResult hands each step's outcome over as the step ends, and what it
// hands over is what Results then holds: the Execution of a run that
// succeeded, the Skip of one that failed. One at a time and two at a time.
func TestOnStepResultReportsWhatResultsHold(t *testing.T) {
	t.Parallel()
	for _, parallel := range []int{0, 2} {
		t.Run(fmt.Sprintf("max_parallel=%d", parallel), func(t *testing.T) {
			t.Parallel()
			root := writeRepo(t, map[string]string{"a/go.mod": "module a", "b/go.mod": "module b", "c/go.mod": "module c"})
			r := newFakeRunner("go")
			r.install("scip-go")
			r.handle("scip-go", func(c Command) (Result, error) {
				out := flagValue(c.Args, "--output")
				if out == "" {
					return Result{Stdout: []byte("scip-go 1.2.3\n")}, nil
				}
				if filepath.Base(c.Dir) == "b" {
					return Result{ExitCode: 1, Stderr: []byte("b is broken")}, errors.New("scip-go: b is broken")
				}
				return Result{}, os.WriteFile(out, minimalSCIPIndex, 0o600)
			})
			cfg := testConfig(root, config.AccuracyAuto)
			cfg.IndexerMaxParallel = parallel
			plan, err := NewPlanWith(context.Background(), root, cfg, Options{Runner: r})
			if err != nil {
				t.Fatalf("NewPlanWith: %v", err)
			}
			var mu sync.Mutex
			got := map[string]string{}
			res, err := Execute(context.Background(), plan, Options{Runner: r, OutputDir: t.TempDir(),
				OnStepResult: func(step Step, out *Execution, skip *Skip) {
					mu.Lock()
					defer mu.Unlock()
					if _, twice := got[step.Project.Dir]; twice {
						t.Errorf("%s reported twice", step.Project.Dir)
					}
					switch {
					case (out == nil) == (skip == nil):
						t.Errorf("%s: want exactly one of out and skip, got %v and %v", step.Project.Dir, out, skip)
					case out != nil:
						got[step.Project.Dir] = "index " + out.IndexPath
					default:
						got[step.Project.Dir] = "skip " + skip.Reason + " " + skip.Diagnostic
					}
				}})
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			want := map[string]string{}
			for _, e := range res.Indexes {
				want[e.Project.Dir] = "index " + e.IndexPath
			}
			for _, s := range res.Skipped {
				want[s.Project.Dir] = "skip " + s.Reason + " " + s.Diagnostic
			}
			if len(res.Indexes) != 2 || len(res.Skipped) != 1 {
				t.Fatalf("results %+v; want two indexes and b skipped", res)
			}
			keys := func(m map[string]string) []string {
				var k []string
				for d, v := range m {
					k = append(k, d+": "+v)
				}
				sort.Strings(k)
				return k
			}
			if fmt.Sprint(keys(got)) != fmt.Sprint(keys(want)) {
				t.Errorf("reported\n%v\nresults hold\n%v", keys(got), keys(want))
			}
		})
	}
}
