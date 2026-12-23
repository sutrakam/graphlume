// Package mcpscope plants tool registrations that bypass the scope.
package mcpscope

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type Server struct {
	sdk   *sdk.Server
	allow []string
}

type in struct{}

type out struct{}

func handler(context.Context, *sdk.CallToolRequest, in) (*sdk.CallToolResult, out, error) {
	return nil, out{}, nil
}

func raw(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) { return nil, nil }

func toolFilter(allow []string) map[string]bool {
	if len(allow) == 0 {
		return nil
	}
	m := map[string]bool{}
	for _, a := range allow {
		m[a] = true
	}
	return m
}

// addTool is the gate. Its own SDK call is a finding the module's allow-list
// exempts.
func addTool[In, Out any](s *Server, allowed map[string]bool, t *sdk.Tool, h sdk.ToolHandlerFor[In, Out]) {
	if allowed != nil && !allowed[t.Name] {
		return
	}
	sdk.AddTool(s.sdk, t, h) // want
}

func (s *Server) planted() {
	sdk.AddTool(s.sdk, &sdk.Tool{Name: "direct"}, handler)                // want
	s.sdk.AddTool(&sdk.Tool{Name: "method"}, raw)                         // want
	addTool(s, nil, &sdk.Tool{Name: "nil-set"}, handler)                  // want
	addTool(s, map[string]bool{"x": true}, &sdk.Tool{Name: "x"}, handler) // want
	everything := map[string]bool{}
	addTool(s, everything, &sdk.Tool{Name: "hand-made"}, handler) // want
}

func (s *Server) registerTools() {
	allowed := toolFilter(s.allow)
	addTool(s, allowed, &sdk.Tool{Name: "scoped"}, handler)
	s.registerMore(allowed)
}

func (s *Server) registerMore(allowed map[string]bool) {
	addTool(s, allowed, &sdk.Tool{Name: "scoped-too"}, handler)
}
