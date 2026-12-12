package context

import (
	"os"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// The registry withholds symbol text until a redactor is wired; the CLI does
// that in production, so the tests here do it too.
func TestMain(m *testing.M) {
	registry.SetSymbolTextRedactor(security.RedactSymbolText)
	os.Exit(m.Run())
}
