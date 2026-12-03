package registry

import (
	"os"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

func TestMain(m *testing.M) {
	SetSymbolTextRedactor(security.RedactSymbolText)
	os.Exit(m.Run())
}
