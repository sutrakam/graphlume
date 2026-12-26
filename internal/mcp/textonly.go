package mcp

import (
	"context"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// textOnly reports whether this server answers protocol sessions in text
// alone: no structuredContent in a tool result and no outputSchema in
// tools/list.
//
// The structured copy repeats the text. Measured over the benchmark's fifty
// questions it made the wire 416 KB for 153 KB of text, and the output schema
// is a fifth of the default tools/list. The compact and minimal profiles exist
// to be cheap in an agent's context, so they drop both; they go together,
// because the protocol requires structuredContent of a tool that advertises an
// output schema. standard and full keep them, and mcp.structured_content
// brings them back on any profile. An allow-list (--tool-profile) runs on the
// full profile and keeps them too.
func (s *Server) textOnly() bool {
	return s.deps.Config.MCPProfile.TextOnly() && !s.deps.Config.MCPStructuredContent
}

// describedFor is a description as this server's clients are given it: where
// they get the text alone, without the sentences that say what the structured
// result holds.
func (s *Server) describedFor(desc string) string {
	if !s.textOnly() || !strings.Contains(desc, "structured result") {
		return desc
	}
	var kept strings.Builder
	for _, sentence := range strings.SplitAfter(desc, ". ") {
		if !strings.Contains(sentence, "structured result") {
			kept.WriteString(sentence)
		}
	}
	return strings.TrimSpace(kept.String())
}

// wireTransport reports whether a front end's answers go to an MCP client:
// a protocol session ("mcp"), or one of the in-process sessions `serve` opens
// to pass a client's call to the server of the index that answers it. The
// others (cli, rest, portal, direct) read the structured answer themselves.
func wireTransport(name string) bool {
	switch name {
	case "mcp", "stdio", "reopen", "root":
		return true
	}
	return false
}

// textOnlyMiddleware drops the structured copy of a tool result and the output
// schemas of a tool list. It never changes the text, and it leaves an error
// result's text as it is.
func textOnlyMiddleware(next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
		res, err := next(ctx, method, req)
		if err != nil {
			return res, err
		}
		switch r := res.(type) {
		case *sdk.CallToolResult:
			if r != nil && r.StructuredContent != nil {
				// A copy: the result may be one an in-process caller, or the
				// audit middleware inside, still holds.
				c := *r
				c.StructuredContent = nil
				return &c, nil
			}
		case *sdk.ListToolsResult:
			if r == nil {
				break
			}
			c := *r
			c.Tools = make([]*sdk.Tool, len(r.Tools))
			for i, t := range r.Tools {
				if t == nil || t.OutputSchema == nil {
					c.Tools[i] = t
					continue
				}
				tc := *t // the registered tool is shared; never edit it
				tc.OutputSchema = nil
				c.Tools[i] = &tc
			}
			return &c, nil
		}
		return res, nil
	}
}
