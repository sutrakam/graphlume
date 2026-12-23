package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// schemaErrorPrefix opens the SDK's own text for arguments that do not match
// a tool's input schema.
const schemaErrorPrefix = `validating "arguments"`

// argsMiddleware is the one place a call's arguments are made forgiving and a
// refusal of them made useful.
//
// A tool that takes a symbol takes it as name or as symbol, whichever the
// caller reaches for: the other spelling is renamed before the schema sees it
// (when both are given, the tool's own spelling wins and the other is
// dropped). And the SDK's schema complaint, which names a JSON path and
// nothing of what to pass instead, is rewritten as invalid_argument with the
// argument names the tool expects.
func (s *Server) argsMiddleware(next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
		call, ok := req.(*sdk.CallToolRequest)
		if method != methodCallTool || !ok || call.Params == nil {
			return next(ctx, method, req)
		}
		names, known := s.toolArgs[call.Params.Name]
		if !known {
			return next(ctx, method, req)
		}
		call.Params.Arguments = aliasSymbolName(call.Params.Arguments, names)

		res, err := next(ctx, method, req)
		tr, ok := res.(*sdk.CallToolResult)
		if err != nil || !ok || tr == nil || !tr.IsError {
			return res, err
		}
		text := resultTextOf(tr)
		if !strings.HasPrefix(text, schemaErrorPrefix) {
			return res, err
		}
		out, _, _ := failEcho("invalid_argument",
			fmt.Sprintf("%s takes these arguments: %s. Check each name and its type, then call again.",
				call.Params.Name, strings.Join(names, ", ")),
			"%s: the arguments do not match its schema"+errEvidenceTail, text, call.Params.Name)
		return out, nil
	}
}

// aliasSymbolName renames symbol to name, or name to symbol, in a call's
// arguments when the tool takes only the other. names are the tool's own.
func aliasSymbolName(raw json.RawMessage, names []string) json.RawMessage {
	hasName, hasSymbol := slices.Contains(names, "name"), slices.Contains(names, "symbol")
	if len(raw) == 0 || hasName == hasSymbol {
		return raw
	}
	own, alias := "name", "symbol"
	if hasSymbol {
		own, alias = "symbol", "name"
	}
	var args map[string]json.RawMessage
	if json.Unmarshal(raw, &args) != nil {
		return raw
	}
	v, given := args[alias]
	if !given {
		return raw
	}
	delete(args, alias)
	if _, has := args[own]; !has {
		args[own] = v
	}
	out, err := json.Marshal(args)
	if err != nil {
		return raw
	}
	return out
}

// resultTextOf is a result's text content, joined.
func resultTextOf(r *sdk.CallToolResult) string {
	var b strings.Builder
	for _, c := range r.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}
