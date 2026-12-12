package regression

import (
	"os"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/testhome"
)

// TestMain runs the package with a throwaway HOME: `graphlume init` registers
// the project under ~/.graphlume.
func TestMain(m *testing.M) { os.Exit(testhome.Run(m)) }
