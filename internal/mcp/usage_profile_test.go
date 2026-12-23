package mcp

import (
	"context"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
)

// activeProfile reports the profile the server was built with. It folded
// compact and frontdoor into minimal, so `stats` named a surface of 8 tools
// for a server exposing one.
func TestActiveProfileReportsCompact(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	for p, want := range map[config.MCPProfile]config.MCPProfile{
		config.MCPCompact:   config.MCPCompact,
		config.MCPFrontdoor: config.MCPCompact,
		config.MCPMinimal:   config.MCPMinimal,
		config.MCPStandard:  config.MCPStandard,
		config.MCPFull:      config.MCPFull,
		"":                  config.MCPMinimal, // profileTools serves minimal for unset
	} {
		db, err := store.OpenMemory(ctx)
		if err != nil {
			t.Fatal(err)
		}
		cfg := config.Defaults()
		cfg.MCPProfile = p
		srv, err := New(Deps{Registry: registry.New(db), Config: cfg})
		if err != nil {
			t.Fatal(err)
		}
		if got := srv.activeProfile(); got != want {
			t.Errorf("profile %q: activeProfile = %q, want %q", p, got, want)
		}
		_ = db.Close()
	}
}
