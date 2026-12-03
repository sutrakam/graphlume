package parse

import (
	"os"
	"testing"
)

// TestMain runs the package with the heap ceiling off unless the variable is
// set, as cmd/graphlume does, so timings match a real run.
func TestMain(m *testing.M) {
	DisableHeapCeilingUnlessSet()
	os.Exit(m.Run())
}
