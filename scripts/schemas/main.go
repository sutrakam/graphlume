// Command schemas writes the JSON Schema of each documented --json output to
// docs/reference/schemas and regenerates docs/reference/graphlume.schema.json
// from the RepoConfig struct. Run it from the repository root after changing
// an output struct or the config: go run ./scripts/schemas
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/satyendrakumarsingh/graphlume/internal/cli"
	"github.com/satyendrakumarsingh/graphlume/internal/jsonschema"
)

func main() {
	if err := writeConfigSchema(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	dir := filepath.Join("docs", "reference", "schemas")
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // G301: a maintainer tool writing committed docs
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for name, v := range cli.JSONDocuments() {
		b, err := jsonschema.Render(name, v, cli.JSONSchemaVersion)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".schema.json"), b, 0o644); err != nil { //nolint:gosec // G306: a maintainer tool writing a committed doc
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}
