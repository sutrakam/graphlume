//go:build soak

package soak

import (
	"os"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
)

// The registry refuses symbol text until a redactor is wired. The CLI does
// that in production; these tests write through the registry directly, so they
// do it here.
func TestMain(m *testing.M) {
	registry.SetSymbolTextRedactor(security.RedactSymbolText)
	os.Exit(m.Run())
}
