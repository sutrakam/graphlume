package pipeline

import (
	"os"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/testhome"
)

// TestMain runs this package with a throwaway HOME: the parity and fixture
// tests run `graphlume init` in-process, which registers the project in
// ~/.graphlume/registry.json (audit C-7).
func TestMain(m *testing.M) {
	parse.DisableHeapCeilingUnlessSet()
	os.Exit(testhome.Run(m))
}
