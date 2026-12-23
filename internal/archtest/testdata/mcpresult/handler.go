// Package mcpresult plants a tool handler that builds its own result.
package mcpresult

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func handler(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "x"}}}, nil // want
}

func value() sdk.CallToolResult {
	return sdk.CallToolResult{IsError: true} // want
}

func clean(res *sdk.CallToolResult) bool { return res != nil && res.IsError }
