package cli

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// TestProfileHelpIdentical: every command that takes --profile shows the same
// help text, and the text names every profile.
func TestProfileHelpIdentical(t *testing.T) {
	g := &Global{}
	cmds := map[string]*cobra.Command{
		"init":               newInitCmd(g),
		"setup":              newSetupCmd(g),
		"install":            newInstallCmd(g),
		"serve":              newServeCmd(g),
		"serve create-token": newServeCreateTokenCmd(g),
		"tool list":          newToolListCmd(g),
	}
	for name, c := range cmds {
		f := c.Flags().Lookup("profile")
		if f == nil {
			t.Fatalf("%s: no --profile flag", name)
		}
		if f.Usage != profileFlagUsage {
			t.Errorf("%s: --profile help = %q, want the shared %q", name, f.Usage, profileFlagUsage)
		}
	}
	for _, p := range []string{"minimal", "standard", "full", "compact", "frontdoor"} {
		if !strings.Contains(profileFlagUsage, p) {
			t.Errorf("shared help does not name profile %q", p)
		}
	}
}
