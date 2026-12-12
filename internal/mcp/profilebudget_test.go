package mcp

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// compactSchemaTokens is the compact profile's schema cost as `graphlume tool
// list --profile compact` measured it on GraphLume's own repository after
// skeleton and handoff joined the front door (868 before) and changes,
// implementations and compress_diff were named in its action list (980 before) and the batch action's items argument joined it (1026 before) and history joined it (1096 before) and writers joined it (1099 before) and outbound joined it (1102 before) and index, status, async and job joined it (1140 before) and flow_verdict and traceback joined its action list (1188 before) and gates and flows_to joined it (1223 before) and shape_check and api_impact joined it (1228 before) and compat joined its action list (1238 before) and pack joined it with its files and symbols arguments (1264 before) and its description gained one example call per action while the action argument stopped listing the actions (1362 before). It is the bound,
// with no allowance: the front door exists to be small, and any growth is a
// decision to re-measure, write down here and in the docs, not drift.
const compactSchemaTokens = 1326

// TestProfileSchemaTokenBudget holds the compact profile to one tool and to
// its measured schema cost. Every exposed schema rides on every request an
// agent makes, so this is the figure the compact profile is chosen for.
func TestProfileSchemaTokenBudget(t *testing.T) {
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	ctx := context.Background()
	inv, err := fs.srv.NewInvoker(ctx, "cli")
	if err != nil {
		t.Fatal(err)
	}
	defer inv.Close()
	tools, err := inv.Tools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Name != "graphlume" {
		t.Fatalf("compact exposes %d tools, want the front door alone", len(tools))
	}
	if got := tools[0].EstimatedTokens; got > compactSchemaTokens {
		t.Fatalf("the compact profile's schema costs %d tokens, over the measured %d; re-measure with "+
			"'graphlume tool list --profile compact' and update the figure here and in the docs", got, compactSchemaTokens)
	}
	t.Logf("compact profile: %d tokens of schema", tools[0].EstimatedTokens)
}
