package mcp

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sutrakam/graphlume/internal/config"
)

func TestFrontdoorCompactProfile(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	tools := fs.srv.Tools()
	if len(tools) != 1 || tools[0] != "graphlume" {
		t.Fatalf("expected only ['graphlume'], got %v", tools)
	}

	ctx := context.Background()

	// 1. Overview action
	res, err := fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "graphlume",
		Arguments: map[string]any{
			"action": "overview",
		},
	})
	if err != nil {
		t.Fatalf("call overview: %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatal("empty response from overview")
	}

	// 2. Search action
	res, err = fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "graphlume",
		Arguments: map[string]any{
			"action": "search",
			"query":  "entry",
		},
	})
	if err != nil {
		t.Fatalf("call search: %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatal("empty response from search")
	}

	// 3. Diff action
	res, err = fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "graphlume",
		Arguments: map[string]any{
			"action": "diff",
			"diff":   "diff --git a/foo.go b/foo.go\n--- a/foo.go\n+++ b/foo.go\n@@ -1,2 +1,2 @@\n-old\n+new",
		},
	})
	if err != nil {
		t.Fatalf("call diff: %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatal("empty response from diff")
	}

	// 4. Query action
	res, err = fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "graphlume",
		Arguments: map[string]any{
			"action": "query",
			"query":  "SELECT count(*) as total_symbols FROM symbols",
		},
	})
	if err != nil {
		t.Fatalf("call query: %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatal("empty response from query")
	}
	qText := res.Content[0].(*sdk.TextContent).Text
	if !strings.Contains(qText, "total_symbols") {
		t.Errorf("expected table with total_symbols, got: %s", qText)
	}

	// 5. Blindspots action
	_, err = fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "graphlume",
		Arguments: map[string]any{
			"action": "blindspots",
		},
	})
	if err != nil {
		t.Fatalf("call blindspots: %v", err)
	}

	// 6. Projects action
	res, err = fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "graphlume",
		Arguments: map[string]any{
			"action": "projects",
		},
	})
	if err != nil {
		t.Fatalf("call projects: %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatal("empty response from projects action")
	}

	// 7. Invalid action gives friendly error
	res, err = fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name: "graphlume",
		Arguments: map[string]any{
			"action": "fly_to_moon",
		},
	})
	if err != nil {
		t.Fatalf("call invalid action: %v", err)
	}
	text := res.Content[0].(*sdk.TextContent).Text
	if !strings.Contains(text, "fly_to_moon") || !strings.Contains(text, "endpoints") || !strings.Contains(text, "blindspots") {
		t.Errorf("expected helpful error for invalid action, got: %s", text)
	}

	// 8. Empty action names all supported action families including estate
	res, err = fs.sess.CallTool(ctx, &sdk.CallToolParams{
		Name:      "graphlume",
		Arguments: map[string]any{"action": ""},
	})
	if err != nil {
		t.Fatalf("call empty action: %v", err)
	}
	emptyText := res.Content[0].(*sdk.TextContent).Text
	if !strings.Contains(emptyText, "estate") || !strings.Contains(emptyText, "paths") {
		t.Errorf("empty action error missing actions: %s", emptyText)
	}

	// 9. Parameter forwarding checks (endpoints, tables, config, blindspots, rename, context, tests)
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"context", map[string]any{"action": "context", "query": "entry", "max_tokens": 2000, "hub_degree_limit": 25, "limit": 5}},
		{"tests", map[string]any{"action": "tests", "name": "entry", "max_depth": 2, "hub_degree_limit": 25}},
		{"impact", map[string]any{"action": "impact", "name": "entry", "hub_degree_limit": 25}},
		{"endpoints", map[string]any{"action": "endpoints", "kind": "GET", "query": "/health", "within": "src/"}},
		{"tables", map[string]any{"action": "tables", "query": "orders", "within": "src/"}},
		{"config", map[string]any{"action": "config", "query": "PORT", "status": "undeclared", "limit": 10}},
		{"blindspots", map[string]any{"action": "blindspots", "kind": "unresolved_call", "limit": 10}},
		{"rename", map[string]any{"action": "rename", "name": "entry", "new_name": "startEntry"}},
	} {
		r, callErr := fs.sess.CallTool(ctx, &sdk.CallToolParams{
			Name:      "graphlume",
			Arguments: tc.args,
		})
		if callErr != nil {
			t.Fatalf("%s: %v", tc.name, callErr)
		}
		if len(r.Content) == 0 {
			t.Fatalf("%s: empty content", tc.name)
		}
	}
}

// TestFrontdoorRoutesSkeletonAndHandoff: the compact profile is one tool, and
// skeleton and handoff are first-class behind it. They are named in its
// description and its action argument, and routed straight to their own
// handlers, so the path containment and secret refusal skeleton applies and
// the budget handoff holds are the same through the front door. Neither
// becomes a second top-level tool.
func TestFrontdoorRoutesSkeletonAndHandoff(t *testing.T) {
	parallelTest(t)
	root, _ := skeletonFixture(t)
	fs := newFullServer(t, seedChain, withRepoRoot(root), withProfile(config.MCPCompact))
	if tools := fs.srv.Tools(); len(tools) != 1 || tools[0] != "graphlume" {
		t.Fatalf("compact must stay one tool, got %v", tools)
	}

	listed, err := fs.sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	tool := listed.Tools[0]
	for _, action := range []string{"skeleton", "handoff"} {
		if !strings.Contains(tool.Description, action) {
			t.Errorf("the front door's description does not name %q:\n%s", action, tool.Description)
		}
		if !strings.Contains(tool.Description, "; "+action+" ") {
			t.Errorf("the description's examples do not show %q:\n%s", action, tool.Description)
		}
	}

	res := callTool(t, fs.sess, "graphlume", map[string]any{"action": "skeleton", "path": "pkg/ok.go"})
	if text := resultText(res); res.IsError || !strings.Contains(text, "func Add") {
		t.Fatalf("skeleton through the front door:\n%s", text)
	}
	if res := callTool(t, fs.sess, "graphlume", map[string]any{"action": "skeleton", "path": ".env"}); (!res.IsError && !strings.Contains(resultText(res), "[REDACTED:sensitive-file]")) ||
		strings.Contains(resultText(res), skeletonCanary) {
		t.Fatalf("the front door served a secret-bearing file:\n%s", resultText(res))
	}

	res = callTool(t, fs.sess, "graphlume", map[string]any{"action": "handoff", "max_tokens": 400, "query": "finish the refactor"})
	if res.IsError {
		t.Fatalf("handoff through the front door:\n%s", resultText(res))
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var r struct {
		Handoff *HandoffCapsule `json:"handoff"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.Handoff == nil {
		t.Fatalf("no handoff capsule in the structured result (%v):\n%s", err, raw)
	}
	if r.Handoff.BudgetTokens != 400 || r.Handoff.Goal != "finish the refactor" {
		t.Fatalf("max_tokens and query did not reach handoff as budget and goal: %+v", r.Handoff)
	}
	if res := callTool(t, fs.sess, "graphlume", map[string]any{"action": "handoff", "name": "--output=/tmp/x"}); !res.IsError {
		t.Fatalf("a base that is a flag was accepted through the front door:\n%s", resultText(res))
	}
}

// TestFrontdoorNamesEveryActionItRoutes: the description's examples show
// every action, and the two refusals name the actions from one list. An
// action routed but left out of that list is one an agent never learns of.
func TestFrontdoorNamesEveryActionItRoutes(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	listed, err := fs.sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	desc := listed.Tools[0].Description
	empty := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": ""}))
	unknown := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "nope"}))
	for _, action := range frontdoorActions {
		if !strings.Contains(desc, " "+action+" ") && !strings.Contains(desc, " "+action+";") {
			t.Errorf("the description's examples do not show %q", action)
		}
		if !strings.Contains(empty, "'"+action+"'") || !strings.Contains(unknown, "'"+action+"'") {
			t.Errorf("the refusals do not name %q:\n%s\n%s", action, empty, unknown)
		}
		res := callTool(t, fs.sess, "graphlume", map[string]any{"action": action})
		if strings.Contains(resultText(res), "Unknown action") {
			t.Errorf("%q is listed but not routed", action)
		}
	}
}

// The front door's edit actions, with edits off and no dry_run asked for,
// are refused like the tools they delegate to. They were turned into silent
// previews that answered "Replaced"/"Deleted" with no error.
func TestFrontdoorEditActionsRefusedWhenEditsOff(t *testing.T) {
	parallelTest(t)
	srv, codeFile := editFixture(t, &countingRefresher{})
	srv.deps.Config.AllowEdits = false
	ctx := context.Background()
	for _, args := range []editArgs{
		{Action: "replace_body", Name: "Add", Content: "\treturn 0"},
		{Action: "insert_after", Name: "Add", Content: "func Sub(a, b int) int { return a - b }"},
		{Action: "safe_delete", Name: "Multiply"},
	} {
		res, _, err := srv.graphlumeEdit(ctx, nil, args)
		if err != nil {
			t.Fatalf("%s: %v", args.Action, err)
		}
		if res == nil || !res.IsError || !strings.Contains(resultText(res), "permission_denied") {
			t.Errorf("%s with edits off was not refused: %s", args.Action, resultText(res))
		}
		args.DryRun = true
		if res, _, err := srv.graphlumeEdit(ctx, nil, args); err != nil || (res != nil && res.IsError) {
			t.Errorf("%s dry_run with edits off failed: %v %s", args.Action, err, resultText(res))
		}
	}
	if curr, _ := os.ReadFile(codeFile); string(curr) != editInitialContent {
		t.Fatal("a refused front-door edit wrote to disk")
	}
}

// overview's guidance names only tools the agent can call: on minimal,
// impact is not registered, so the hint names the profile that has it; on
// compact it is the front door's action.
func TestOverviewHintsNameOnlyReachableTools(t *testing.T) {
	parallelTest(t)
	min := newFullServer(t, seedChain, withProfile(config.MCPMinimal))
	text := resultText(callTool(t, min.sess, "overview", map[string]any{}))
	if strings.Contains(text, "Call 'impact'") || !strings.Contains(text, "The standard profile has 'impact'") {
		t.Errorf("minimal overview sends the agent to an unregistered impact:\n%s", text)
	}
	if !strings.Contains(text, "Call 'callers'") {
		t.Errorf("minimal overview does not name its registered callers:\n%s", text)
	}
	compact := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	text = resultText(callTool(t, compact.sess, "graphlume", map[string]any{"action": "overview"}))
	if !strings.Contains(text, `graphlume {action: "impact"}`) {
		t.Errorf("compact overview does not route impact through the front door:\n%s", text)
	}
}

// The front door routes a subset of the tools. An action naming a tool it
// leaves out is told which profile has that tool; a name no profile has is
// still an unknown action.
func TestFrontdoorNamesTheProfileOfAToolItDoesNotRoute(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	for action, profile := range map[string]string{"hotspots": "full", "coverage": "standard", "policy": "full"} {
		res := callTool(t, fs.sess, "graphlume", map[string]any{"action": action})
		text := resultText(res)
		if !res.IsError || !strings.Contains(text, "unsupported") || !strings.Contains(text, "--profile "+profile) {
			t.Errorf("%s: want a refusal naming the %s profile, got:\n%s", action, profile, text)
		}
	}
	if text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": "nope"})); !strings.Contains(text, "Unknown action") {
		t.Errorf("an unknown action is not refused as unknown:\n%s", text)
	}
}

func TestFrontDoorDescriptionIsAccurate(t *testing.T) {
	parallelTest(t)
	desc := toolDescriptions()["graphlume"]
	if !strings.Contains(desc, "full-text") {
		t.Errorf("graphlume description should say 'full-text', got: %s", desc)
	}
	if strings.Contains(desc, "regex") {
		t.Errorf("graphlume description should not say 'regex', got: %s", desc)
	}
	if !strings.Contains(desc, "changes, owners, and hotspots, need full") {
		t.Errorf("graphlume description should state 'changes, owners, and hotspots, need full', got: %s", desc)
	}
}

func TestFrontDoorImpactUsesDiff(t *testing.T) {
	parallelTest(t)
	fs := newFullServer(t, seedChain, withProfile(config.MCPCompact))
	diffText := "diff --git a/svc/pay.go b/svc/pay.go\n--- a/svc/pay.go\n+++ b/svc/pay.go\n@@ -1,2 +1,2 @@\n-old\n+new\n"
	res := callTool(t, fs.sess, "graphlume", map[string]any{
		"action": "impact",
		"diff":   diffText,
	})
	if res.IsError {
		t.Fatalf("impact with diff failed: %s", resultText(res))
	}
	text := resultText(res)
	if !strings.Contains(text, "svc/pay.go") {
		t.Errorf("impact dry_run did not see diff file svc/pay.go:\n%s", text)
	}
}

func listedToolNames(t *testing.T, opts ...fullOption) (map[string]*sdk.Tool, fullServer) {
	t.Helper()
	fs := newFullServer(t, seedChain, opts...)
	res, err := fs.sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]*sdk.Tool{}
	for _, tl := range res.Tools {
		m[tl.Name] = tl
	}
	return m, fs
}

// Every listed tool carries a title and the three hints, and only a tool that
// writes drops readOnlyHint.
func TestEveryToolAnnotated(t *testing.T) {
	parallelTest(t)
	for _, p := range []config.MCPProfile{config.MCPMinimal, config.MCPStandard, config.MCPFull, config.MCPCompact} {
		tools, _ := listedToolNames(t, withProfile(p), func(d *Deps) { d.Config.AllowEdits = true })
		if len(tools) == 0 {
			t.Fatalf("%s lists no tools", p)
		}
		for name, tl := range tools {
			a := tl.Annotations
			if a == nil || a.Title == "" || a.DestructiveHint == nil {
				t.Errorf("%s/%s lacks annotations: %+v", p, name, a)
				continue
			}
			if name == "graphlume_edit" {
				if a.ReadOnlyHint || !*a.DestructiveHint {
					t.Errorf("graphlume_edit is annotated as harmless: %+v", a)
				}
			} else if !a.ReadOnlyHint || *a.DestructiveHint || !a.IdempotentHint {
				t.Errorf("%s/%s is not annotated read-only: %+v", p, name, a)
			}
		}
	}
}

// With edits off the edit tool is not listed and the front door refuses its
// actions, dry run included; with edits on the tool is listed.
func TestEditActionsNotInReadOnlyFrontDoor(t *testing.T) {
	parallelTest(t)
	tools, fs := listedToolNames(t, withProfile(config.MCPCompact))
	if _, ok := tools["graphlume_edit"]; ok {
		t.Fatal("graphlume_edit is listed without --allow-edits")
	}
	schema, _ := json.Marshal(tools["graphlume"].InputSchema)
	for _, a := range []string{"replace_body", "insert_after", "safe_delete"} {
		if strings.Contains(string(schema), a) {
			t.Errorf("front door schema still lists %s", a)
		}
		text := resultText(callTool(t, fs.sess, "graphlume", map[string]any{"action": a, "name": "Add", "content": "x", "dry_run": true}))
		if !strings.Contains(text, "graphlume_edit") || !strings.Contains(text, "--allow-edits") {
			t.Errorf("%s not pointed at graphlume_edit: %s", a, text)
		}
	}
	tools, _ = listedToolNames(t, withProfile(config.MCPCompact), func(d *Deps) { d.Config.AllowEdits = true })
	if _, ok := tools["graphlume_edit"]; !ok {
		t.Fatal("graphlume_edit is not listed with edits allowed")
	}
}
