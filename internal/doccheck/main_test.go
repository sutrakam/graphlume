package doccheck

import (
	"os"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/testhome"
)

// TestMain runs this package with a throwaway HOME: its tests run commands
// in-process through internal/cli, which write under the user's home (the
// project registry, client configs) (audit C-7).
func TestMain(m *testing.M) {
	os.Exit(testhome.Run(m))
}
