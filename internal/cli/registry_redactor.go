package cli

import (
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// The registry is an adapter and may not import security (docs/development.md
// §1), so the symbol-text redactor is injected here, at the layer above it.
func init() { registry.SetSymbolTextRedactor(security.RedactSymbolText) }
