package scale

import (
	"os"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/testhome"
)

// TestMain runs this package with a throwaway HOME: indexTree runs
// `graphlume init` in-process, which registers the project in
// ~/.graphlume/registry.json (audit C-7).
func TestMain(m *testing.M) { os.Exit(testhome.Run(m)) }
