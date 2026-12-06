package pipeline

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// Not parallel: it reads a process-wide counter.
func TestIncrementalSyncReadsNoRunWideNameList(t *testing.T) {
	h := newHarness(t, crossingTree(12))
	h.resolveAll()
	before := registry.RunWideNameScans()
	h.write(implPath(3), "export function walk(x) {\n  return x;\n}\n")
	h.syncWith(EngineV2)
	h.write("services/s4/use.js", "import { run as go2 } from './impl4';\n\nexport function go() {\n  go2(1);\n}\n")
	h.syncWith(EngineV2)
	if n := registry.RunWideNameScans() - before; n != 0 {
		t.Errorf("two incremental passes read the run's whole receiver or import list %d times, want 0", n)
	}
}
