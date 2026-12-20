package pipeline

import (
	"sync"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

// The callable-flow analyses share one byte budget, so the flowAhead workers
// cannot each hold a large file's tree at once, and every analysis gives its
// weight back: a weight kept would stall the resolver for the rest of the run.
func TestCallableFlowAnalysesReturnTheirBudget(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"a.go": "package a\n\nfunc run(f func()) { f() }\n\nfunc target() {}\n\nfunc main() { run(target) }\n"})
	flow := callableFlow(root)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			flow(registry.FileRefs{Path: "a.go", Language: "go"})
		}()
	}
	wg.Wait()
	callableFlowBytes.mu.Lock()
	defer callableFlowBytes.mu.Unlock()
	if callableFlowBytes.available != callableFlowBytes.total || callableFlowBytes.total != callableFlowInFlightBytes {
		t.Errorf("budget %d of %d available after the analyses, want all of %d", callableFlowBytes.available, callableFlowBytes.total, callableFlowInFlightBytes)
	}
}
