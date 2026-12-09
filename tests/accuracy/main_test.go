package accuracy

import (
	"os"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// The registry refuses symbol text until a redactor is wired; the CLI does
// that in production, and these tests drive the indexer directly.
func TestMain(m *testing.M) {
	registry.SetSymbolTextRedactor(security.RedactSymbolText)
	os.Exit(m.Run())
}
