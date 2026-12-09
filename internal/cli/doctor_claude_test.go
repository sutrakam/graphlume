package cli

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
)

// The tool-list check lists the profile the project configures, the one its
// sessions are sent, not a fixed one.
func TestClaudeToolListCheckUsesTheConfiguredProfile(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	g := testGlobal(t, root)
	g.cfg.MCPProfile = config.MCPStandard
	c := claudeToolListCheck(context.Background(), g)
	_, standard := devmcp.ProfileTools()
	want := fmt.Sprintf("%d tools, standard profile", len(standard))
	if c.Status != "ok" || !strings.Contains(c.Detail, want) {
		t.Fatalf("tool list check = %s %q, want ok and %q", c.Status, c.Detail, want)
	}
}
