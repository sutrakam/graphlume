package main

import (
	"os"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// writeConfigSchema regenerates docs/reference/graphlume.schema.json from the
// RepoConfig struct.
func writeConfigSchema() error {
	b, err := config.RepoConfigSchema()
	if err != nil {
		return err
	}
	return os.WriteFile("docs/reference/graphlume.schema.json", b, 0o644) //nolint:gosec // a maintainer tool writing a committed doc
}
