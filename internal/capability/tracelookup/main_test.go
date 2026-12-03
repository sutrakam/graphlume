package tracelookup

import (
	"os"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// The registry's symbol-text redactor is injected (it may not import
// security); production wires it in internal/cli, tests wire it here.
func TestMain(m *testing.M) {
	registry.SetSymbolTextRedactor(security.RedactSymbolText)
	os.Exit(m.Run())
}
