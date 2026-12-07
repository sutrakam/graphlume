package cli

import (
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// checkProfileFlag refuses a --profile that names no MCP profile. init,
// setup, install and serve share it, so an unknown profile is an error
// everywhere rather than replaced by the default in some of them. An empty
// value is "not given".
func checkProfileFlag(profile string) error {
	if profile == "" || config.MCPProfile(profile).Valid() {
		return nil
	}
	return fmt.Errorf("%w: --profile %q: want minimal, standard, full, compact or frontdoor", errInvalidArgument, profile)
}
