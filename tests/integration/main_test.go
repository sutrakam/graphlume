package integration

import (
	"os"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// The registry refuses symbol text until a redactor is wired. The CLI does
// that in production; these tests drive the indexer directly, so they do it
// here.
func TestMain(m *testing.M) {
	registry.SetSymbolTextRedactor(security.RedactSymbolText)
	os.Exit(m.Run())
}
