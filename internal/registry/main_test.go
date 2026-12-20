package registry

import (
	"os"
	"testing"

	"github.com/sutrakam/graphlume/internal/extractver"
	"github.com/sutrakam/graphlume/internal/security"
)

func TestMain(m *testing.M) {
	SetSymbolTextRedactor(security.RedactSymbolText)
	SetExtractorVersioner(extractver.ForFile)
	os.Exit(m.Run())
}
