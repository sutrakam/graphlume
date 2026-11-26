package edit

import (
	"fmt"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
)

// VerifySyntax checks modified in-memory file buffers for syntax errors before
// committing any writes to disk.
func VerifySyntax(prepared []Prepared) error {
	fset := token.NewFileSet()
	for _, p := range prepared {
		ext := strings.ToLower(filepath.Ext(p.Path))
		if ext == ".go" {
			if _, err := parser.ParseFile(fset, p.Path, p.after, parser.SkipObjectResolution); err != nil {
				return fmt.Errorf("syntax check failed for %s: %w", p.Path, err)
			}
		}
	}
	return nil
}
