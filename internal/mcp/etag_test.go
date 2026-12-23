package mcp

import (
	"context"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func etagOf(t *testing.T, res *sdk.CallToolResult) string {
	t.Helper()
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			for _, ln := range strings.Split(tc.Text, "\n") {
				if v, ok := strings.CutPrefix(ln, "etag: "); ok {
					return v
				}
			}
		}
	}
	return ""
}

func etagCall(t *testing.T, fs fullServer, args map[string]any) *sdk.CallToolResult {
	t.Helper()
	res, err := fs.sess.CallTool(context.Background(), &sdk.CallToolParams{Name: "graphlume", Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestEtagNotModified(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile("compact"))
	args := map[string]any{"action": "search", "query": "entry"}
	tag := etagOf(t, etagCall(t, fs, args))
	if tag == "" {
		t.Fatal("answer carries no etag")
	}
	args["if_none_match"] = tag
	res := etagCall(t, fs, args)
	text := res.Content[0].(*sdk.TextContent).Text
	if !strings.Contains(text, "not_modified") {
		t.Fatalf("matching if_none_match did not answer not_modified:\n%s", text)
	}
	args["query"] = "middle"
	if strings.Contains(etagCall(t, fs, args).Content[0].(*sdk.TextContent).Text, "not_modified") {
		t.Fatal("different arguments answered not_modified")
	}
}

func TestEtagChangesAfterUpdate(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile("compact"))
	args := map[string]any{"action": "search", "query": "entry"}
	before := etagOf(t, etagCall(t, fs, args))

	ctx := context.Background()
	run, err := fs.reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	seedChain(ctx, fs.reg, run.ID)
	if err := fs.reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	args["if_none_match"] = before
	res := etagCall(t, fs, args)
	if strings.Contains(res.Content[0].(*sdk.TextContent).Text, "not_modified") {
		t.Fatal("old etag still answered not_modified after the index changed")
	}
	if after := etagOf(t, res); after == "" || after == before {
		t.Fatalf("etag did not change: %q -> %q", before, after)
	}
}
