package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func frontDoorListing(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cfg := config.Defaults()
	cfg.MCPProfile = config.MCPCompact
	srv, err := New(Deps{Registry: registry.New(db), Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	clientT, serverT := sdk.NewInMemoryTransports()
	go func() { _ = srv.Run(ctx, serverT) }()
	sess, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	res, err := sess.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(res.Tools)
	return string(b)
}

// Off by default: an unchanged tool listing keeps the prompt-cache prefix.
func TestFrontDoorHasNoMetaByDefault(t *testing.T) {
	t.Setenv("GRAPHLUME_MCP_ALWAYS_LOAD", "")
	if s := frontDoorListing(t); strings.Contains(s, "alwaysLoad") {
		t.Fatalf("front door carries _meta without the opt-in: %s", s)
	}
}

// GRAPHLUME_MCP_ALWAYS_LOAD=1 asks Claude Code (v2.1.285+) to load the front
// door up front instead of deferring it behind tool search.
func TestFrontDoorAlwaysLoadOptIn(t *testing.T) {
	t.Setenv("GRAPHLUME_MCP_ALWAYS_LOAD", "1")
	if s := frontDoorListing(t); !strings.Contains(s, `"_meta":{"anthropic/alwaysLoad":true}`) {
		t.Fatalf("front door listing lacks the opt-in _meta: %s", s)
	}
}
