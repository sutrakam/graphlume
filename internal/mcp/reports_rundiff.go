package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// ---------------------------------------------------------------- rundiff

type runDiffArgs struct {
	From string `json:"from" jsonschema:"Required. The older run: its id, or the commit SHA (or a prefix of it) recorded when it was indexed."`
	To   string `json:"to,omitempty" jsonschema:"The newer run, named the same way. Default: the committed run."`
}

// rundiff is graphlume diff between two runs of this index: definitions,
// relationships, routes and tables that changed, by content identity. It
// never names another index file, so it reads only this repository's.
func (s *Server) reportRunDiff(ctx context.Context, req *sdk.CallToolRequest, a runDiffArgs) (*sdk.CallToolResult, *reportOut, error) {
	from := strings.TrimSpace(a.From)
	if from == "" {
		return badArgs(fmt.Errorf("from is required: name the older run by its id or its commit SHA"))
	}
	cmd := []string{"diff", "--json", flag("from", from)}
	if to := strings.TrimSpace(a.To); to != "" {
		cmd = append(cmd, flag("to", to))
	}
	return s.runReport(ctx, req, reportRun{
		json: cmd,
		summary: func(raw json.RawMessage) (string, string) {
			m := jsonFields(raw)
			var base, head struct {
				RunID int64 `json:"run_id"`
			}
			_ = json.Unmarshal(m["base"], &base)
			_ = json.Unmarshal(m["head"], &head)
			n := func(key string) int { return max(jsonLen(m, key), 0) }
			line := fmt.Sprintf("Run %d to run %d: %d definition change(s), %d relationship change(s), %d route change(s), %d table change(s).",
				base.RunID, head.RunID, n("symbols"), n("edges"), n("endpoints"), n("tables"))
			var c struct {
				Comparable bool `json:"comparable"`
			}
			_ = json.Unmarshal(m["caveats"], &c)
			if !c.Comparable {
				line += " The two runs are not fully comparable: read caveats before treating an absence as a deletion."
			}
			return line, ""
		},
	})
}
