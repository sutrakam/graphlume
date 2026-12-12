package deploy

import (
	"os"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/testhome"
)

// TestMain gives the package a throwaway HOME: the tests build the command
// tree in-process, and its commands write under the user's home.
func TestMain(m *testing.M) {
	os.Exit(testhome.Run(m))
}
