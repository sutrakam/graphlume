package registry

import (
	"os"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/extractver"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

func TestMain(m *testing.M) {
	SetSymbolTextRedactor(security.RedactSymbolText)
	SetExtractorVersioner(extractver.Of)
	os.Exit(m.Run())
}
