package mcp

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/graph"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/store"
)

// hintServer connects a client to a server over an empty committed index with
// the given config tweaks and allow-list.
func hintServer(t *testing.T, tweak func(*config.Config), allow []string) *sdk.ClientSession {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.ProjectName = "testproj"
	cfg.MCPProfile = config.MCPFull
	tweak(&cfg)
	srv, err := New(Deps{Registry: reg, Graph: graph.New(db), Config: cfg, AllowTools: allow})
	if err != nil {
		t.Fatal(err)
	}
	return connectTo(t, srv)
}

func TestEveryToolAnnotatedFullAndFrontdoor(t *testing.T) {
	parallelTest(t)
	for _, profile := range []config.MCPProfile{config.MCPFull, config.MCPFrontdoor} {
		sess := hintServer(t, func(c *config.Config) { c.MCPProfile = profile; c.AllowEdits = true }, nil)
		tools := listedTools(t, sess)
		if len(tools) == 0 {
			t.Fatalf("%s: no tools", profile)
		}
		for name, tl := range tools {
			if tl.Annotations == nil || tl.Annotations.DestructiveHint == nil {
				t.Errorf("%s: tool %q lacks readOnlyHint/destructiveHint", profile, name)
				continue
			}
			if name == "graphlume_edit" {
				if tl.Annotations.ReadOnlyHint || !*tl.Annotations.DestructiveHint {
					t.Errorf("graphlume_edit with edits on must be a write tool: %+v", tl.Annotations)
				}
			} else if !tl.Annotations.ReadOnlyHint || *tl.Annotations.DestructiveHint {
				t.Errorf("%q should be read-only and non-destructive: %+v", name, tl.Annotations)
			}
		}
	}
}

func TestReadOnlyServeHasNoWriteTools(t *testing.T) {
	parallelTest(t)
	sess := hintServer(t, func(c *config.Config) {
		c.MCPProfile = config.MCPFrontdoor
		c.AllowEdits, c.ReadOnly = true, true
	}, nil)
	if _, ok := listedTools(t, sess)["graphlume_edit"]; ok {
		t.Error("graphlume_edit is listed on a read-only server, even with edits allowed")
	}
	tl := listedTools(t, sess)["graphlume"]
	if tl == nil {
		t.Fatal("no front door")
	}
	if !tl.Annotations.ReadOnlyHint {
		t.Error("read-only server's front door must be readOnlyHint")
	}
	// The front door names its actions in the description's examples (one
	// working call per action), not in the action argument's schema; a
	// write action named in either place is one offered to a read-only
	// session.
	raw, _ := json.Marshal(tl.InputSchema)
	word := func(text, a string) bool {
		return regexp.MustCompile(`(^|[^a-z_])` + a + `([^a-z_]|$)`).MatchString(text)
	}
	for _, a := range frontdoorWriteActions {
		if word(string(raw), a) {
			t.Errorf("schema still offers write action %q", a)
		}
		if word(tl.Description, a) {
			t.Errorf("description still offers write action %q:\n%s", a, tl.Description)
		}
	}
	for _, a := range frontdoorActions {
		if !strings.Contains(tl.Description, ": "+a+" ") && !strings.Contains(tl.Description, "; "+a+" ") &&
			!strings.Contains(tl.Description, "; "+a+";") && !strings.Contains(tl.Description, "; "+a+".") {
			t.Errorf("description's examples lost read action %q:\n%s", a, tl.Description)
		}
	}
	res, err := sess.CallTool(context.Background(), &sdk.CallToolParams{
		Name: "graphlume", Arguments: map[string]any{"action": "safe_delete", "name": "X", "dry_run": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Error("a write action on a read-only server must be refused")
	}
}

func TestToolProfileScout(t *testing.T) {
	parallelTest(t)
	for name, want := range map[string]int{"scout": 8, "analysis": 13} {
		names, ok := ToolProfileNames(name)
		if !ok || len(names) != want {
			t.Fatalf("%s: got %d names, ok=%v", name, len(names), ok)
		}
		sess := hintServer(t, func(*config.Config) {}, names)
		got := toolNames(t, sess)
		for _, g := range got {
			if !slices.Contains(names, g) {
				t.Errorf("%s lists %q outside its set", name, g)
			}
		}
		if len(got) != want {
			t.Errorf("%s: lists %d tools %v, want %d", name, len(got), got, want)
		}
	}
	if _, ok := ToolProfileNames("nope"); ok {
		t.Error("unknown profile accepted")
	}
}

func TestAlwaysLoadMeta(t *testing.T) {
	parallelTest(t)
	tools := listedTools(t, hintServer(t, func(*config.Config) {}, nil))
	for _, name := range []string{"context", "symbol", "search"} {
		tl := tools[name]
		if tl == nil || tl.Meta["anthropic/alwaysLoad"] != true {
			t.Errorf("%s lacks _meta anthropic/alwaysLoad", name)
		}
	}
	if tools["callers"].Meta["anthropic/alwaysLoad"] != nil {
		t.Error("callers must stay deferred")
	}
}
