// Command schemas regenerates docs/reference/graphlume.schema.json from the
// RepoConfig struct. Run it from the repository root: go run ./scripts/schemas
package main

import (
	"fmt"
	"os"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func main() {
	b, err := config.RepoConfigSchema()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile("docs/reference/graphlume.schema.json", b, 0o644); err != nil { //nolint:gosec // a maintainer tool writing a committed doc
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
