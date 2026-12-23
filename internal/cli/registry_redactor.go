package cli

import (
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
)

// The registry is an adapter and may not import security (docs/development.md
// §1), so the symbol-text redactor is injected here, at the layer above it.
func init() { registry.SetSymbolTextRedactor(security.RedactSymbolText) }
