package cli

import (
	"fmt"

	"github.com/spf13/cobra"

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

// profileFlagUsage is the help every --profile flag shows. Cobra appends the
// command's own default, so only that part differs between commands.
const profileFlagUsage = "MCP tool profile: minimal, standard, full, compact (frontdoor is an alias)"

// addProfileFlag registers --profile on cmd with the shared help. def is the
// command's default; an empty def means "not given".
func addProfileFlag(cmd *cobra.Command, p *string, def string) {
	cmd.Flags().StringVar(p, "profile", def, profileFlagUsage)
}
