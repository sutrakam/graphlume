package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/config"
)

// wireShape lists a profile's tools and calls one, and reports what a
// protocol client received: how many tools carried an output schema, and
// whether the answer carried structuredContent.
func wireShape(t *testing.T, fs fullServer) (tools, withSchema int, structured bool, text string) {
	t.Helper()
	ctx := context.Background()
	listed, err := fs.sess.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	name, args := "callers", map[string]any{"name": "leaf"}
	for _, tl := range listed.Tools {
		tools++
		if tl.OutputSchema != nil {
			withSchema++
		}
		if tl.Name == "graphlume" {
			name, args = "graphlume", map[string]any{"action": "callers", "name": "leaf"}
		}
	}
	res, err := fs.sess.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("%s failed: %+v", name, res.Content)
	}
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			text += tc.Text
		}
	}
	return tools, withSchema, res.StructuredContent != nil, text
}

// The compact and minimal profiles answer a protocol client in text alone: no
// output schema in tools/list and no structuredContent in a result. The
// protocol requires the second of a tool that advertises the first, so they
// go together. standard and full send both, as before.
func TestTextOnlyProfilesSendNoStructuredCopy(t *testing.T) {
	parallelTest(t)
	for _, tc := range []struct {
		profile config.MCPProfile
		opt     bool
		want    bool // structured copy and output schema present
	}{
		{config.MCPCompact, false, false},
		{config.MCPFrontdoor, false, false},
		{config.MCPMinimal, false, false},
		{config.MCPStandard, false, true},
		{config.MCPFull, false, true},
		{config.MCPCompact, true, true},
		{config.MCPMinimal, true, true},
	} {
		name := string(tc.profile)
		if tc.opt {
			name += "+structured_content"
		}
		t.Run(name, func(t *testing.T) {
			fs := newFullServer(t, seedChain, func(d *Deps) {
				d.Config.MCPProfile = tc.profile
				d.Config.MCPStructuredContent = tc.opt
			})
			tools, withSchema, structured, text := wireShape(t, fs)
			if tools == 0 {
				t.Fatal("no tools listed")
			}
			if tc.want {
				if withSchema != tools {
					t.Errorf("%d of %d tools advertise an output schema, want all", withSchema, tools)
				}
				if !structured {
					t.Error("the answer carries no structuredContent")
				}
			} else {
				if withSchema != 0 {
					t.Errorf("%d of %d tools advertise an output schema, want none", withSchema, tools)
				}
				if structured {
					t.Error("the answer carries structuredContent")
				}
			}
			// The text is the answer on every profile.
			if !strings.Contains(text, "middle") {
				t.Errorf("answer text does not name the caller:\n%s", text)
			}
		})
	}
}

// An in-process caller (the CLI, the REST front end, the portal) decodes the
// structured answer, so a text-only profile still hands it one, and the tools
// a later protocol client lists are not changed by an earlier listing.
func TestTextOnlyKeepsStructuredForInProcessCallers(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPMinimal), textOnlyWire)
	if _, withSchema, structured, _ := wireShape(t, fs); withSchema != 0 || structured {
		t.Fatalf("protocol session: %d output schemas, structured=%v", withSchema, structured)
	}
	resp, raw, err := fs.srv.CallDirect(context.Background(), "callers", map[string]any{"name": "leaf"})
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 || resp.Summary == "" || len(resp.Items) == 0 {
		t.Fatalf("CallDirect lost the structured answer: %d bytes, %+v", len(raw), resp)
	}
	var back Response
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
}

// What the audit log and session stats count as structured bytes is what was
// sent: nothing, to a protocol client of a text-only profile.
func TestTextOnlyCountsNoStructuredBytes(t *testing.T) {
	parallelTest(t)
	for _, tc := range []struct {
		profile config.MCPProfile
		want    bool
	}{{config.MCPMinimal, false}, {config.MCPStandard, true}} {
		fs := newFullServer(t, seedChain, withProfile(tc.profile), textOnlyWire)
		if _, err := fs.sess.CallTool(context.Background(), &sdk.CallToolParams{Name: "callers", Arguments: map[string]any{"name": "leaf"}}); err != nil {
			t.Fatal(err)
		}
		var got int64
		fs.srv.usage.mu.Lock()
		entries := make([]*usageEntry, 0, len(fs.srv.usage.byID))
		for _, e := range fs.srv.usage.byID {
			entries = append(entries, e)
		}
		fs.srv.usage.mu.Unlock()
		for _, e := range entries {
			got += e.usage.snapshot().StructuredBytes
		}
		if (got > 0) != tc.want {
			t.Errorf("%s: structured bytes counted = %d, want >0: %v", tc.profile, got, tc.want)
		}
	}
}
