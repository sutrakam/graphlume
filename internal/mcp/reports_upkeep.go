package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// ---------------------------------------------------------------- upkeep

// upkeep says what keeps this index current and proven: compiler proof, git
// hooks or a watcher, Claude Code registration, the estate file. The answer is
// `graphlume upkeep`'s JSON; the text is one sentence built from it.
func (s *Server) reportUpkeep(ctx context.Context, req *sdk.CallToolRequest, _ emptyArgs) (*sdk.CallToolResult, *reportOut, error) {
	return s.runReport(ctx, req, reportRun{
		json: []string{"upkeep", "--json"},
		summary: func(raw json.RawMessage) (string, string) {
			var u struct {
				CompilerProof struct {
					Present bool   `json:"present"`
					Summary string `json:"summary"`
				} `json:"compiler_proof"`
				KeepCurrent struct {
					Mode string `json:"mode"`
				} `json:"keep_current"`
				ClaudeCode struct {
					MCP struct {
						Status string `json:"status"`
					} `json:"mcp"`
				} `json:"claude_code"`
				Estate struct {
					Configured bool   `json:"configured"`
					Members    int    `json:"members"`
					Error      string `json:"error"`
				} `json:"estate"`
			}
			_ = json.Unmarshal(raw, &u)
			proof := "not run"
			if u.CompilerProof.Present && u.CompilerProof.Summary != "" {
				proof = u.CompilerProof.Summary
			}
			kept := map[string]string{"hooks": "git hooks", "watch": "graphlume watch", "hooks+watch": "git hooks and graphlume watch"}[u.KeepCurrent.Mode]
			if kept == "" {
				kept = "nothing: it changes only when graphlume index runs"
			}
			claude := "not registered"
			if u.ClaudeCode.MCP.Status == "ok" {
				claude = "registered"
			}
			estate := "none configured"
			switch {
			case u.Estate.Error != "":
				estate = "configured, but its file cannot be read"
			case u.Estate.Configured:
				estate = fmt.Sprintf("%d member(s)", u.Estate.Members)
			}
			return fmt.Sprintf("Compiler proof: %s. Kept current by %s. Claude Code: %s. Estate: %s. Read-only: nothing was changed.",
				proof, kept, claude, estate), ""
		},
	})
}
