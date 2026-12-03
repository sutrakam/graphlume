package cli

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// TestDefaultProfileAgreement: every command that picks an MCP profile when
// the user names none picks config.DefaultProfile. They disagreed four ways
// (minimal, standard, compact, and install deferring to serve's minimal).
func TestDefaultProfileAgreement(t *testing.T) {
	want := string(config.DefaultProfile)
	if !config.DefaultProfile.Valid() {
		t.Fatalf("DefaultProfile %q is not a valid profile", want)
	}
	if got := config.Defaults().MCPProfile; got != config.DefaultProfile {
		t.Errorf("config.Defaults().MCPProfile = %q, want %q", got, want)
	}
	g := &Global{}
	for name, def := range map[string]string{
		"setup": newSetupCmd(g).Flags().Lookup("profile").DefValue,
		"init":  newInitCmd(g).Flags().Lookup("profile").DefValue,
	} {
		if def != want {
			t.Errorf("%s --profile default = %q, want %q", name, def, want)
		}
	}
	// install and serve name no profile: the agent then gets config.Defaults(),
	// which is DefaultProfile. Pinning one here would be a fifth default.
	for name, def := range map[string]string{
		"install": newInstallCmd(g).Flags().Lookup("profile").DefValue,
		"serve":   newServeCmd(g).Flags().Lookup("profile").DefValue,
	} {
		if def != "" {
			t.Errorf("%s --profile default = %q, want empty (defer to config)", name, def)
		}
	}
}
