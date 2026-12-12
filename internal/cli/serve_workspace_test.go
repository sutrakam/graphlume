package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// pendingAnswer connects a client on MCP 2026-07-28, which declares no roots
// and cannot be asked for any, to a server for a project with no index, and
// returns its answer to one call.
func pendingAnswer(t *testing.T, g *Global) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	srv, stop, err := openPendingAgentServer(ctx, g, agentServerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	clientT, serverT := sdk.NewInMemoryTransports()
	go func() { _ = srv.Run(ctx, serverT) }()

	cs, err := sdk.NewClient(&sdk.Implementation{Name: "ws-test", Version: "1"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	if got := cs.InitializeResult().ProtocolVersion; got != "2026-07-28" {
		t.Fatalf("negotiated %s, want 2026-07-28", got)
	}
	res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "overview", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			text.WriteString(tc.Text)
		}
	}
	return text.String()
}

// globalFor is the state `serve` has for a project root, with Project set as
// --project sets it ("" when it was not given).
func globalFor(t *testing.T, root, project string) *Global {
	t.Helper()
	g := testGlobal(t, root)
	g.Project = project
	return g
}

// TestWorkspaceDiscoveryWithoutRoots: a client on MCP 2026-07-28 cannot be
// asked for its roots, so the project comes from --project, then the working
// directory (which the entry install writes relies on), and when neither is a
// project folder every answer says so instead of guessing.
func TestWorkspaceDiscoveryWithoutRoots(t *testing.T) {
	home := isolateHome(t)
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	// The in-memory client answers no roots request, so without --project
	// every answer first sat through all of rootsRetryDelays (7.5 s). The
	// requests are still made and still go unanswered, only sooner.
	oldDelays := rootsRetryDelays
	rootsRetryDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond}
	t.Cleanup(func() { rootsRetryDelays = oldDelays })
	project := filepath.Join(home, "src", "payments")
	elsewhere := filepath.Join(home, "src", "other")
	for _, d := range []string{project, elsewhere} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("--project", func(t *testing.T) {
		text := pendingAnswer(t, globalFor(t, project, project))
		if !strings.Contains(text, "Project: "+project) {
			t.Fatalf("answer:\n%s", text)
		}
	})

	t.Run("the entry install wrote", func(t *testing.T) {
		// install names no project on purpose, so one entry serves every
		// project the agent starts in: the folder decides, not a pinned path.
		if out, err := run(t, project, "install", "--only", "claude-code", "--create", "--no-rules"); err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
		b, err := os.ReadFile(filepath.Join(home, ".claude.json"))
		if err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			MCPServers map[string]struct {
				Args []string `json:"args"`
			} `json:"mcpServers"`
		}
		if err := json.Unmarshal(b, &cfg); err != nil {
			t.Fatal(err)
		}
		args := cfg.MCPServers[agentMCPName].Args
		if len(args) == 0 || args[0] != "serve" {
			t.Fatalf("install wrote %v, want a serve entry", args)
		}
		for _, a := range args {
			if a == "--project" {
				t.Fatalf("install pinned a project into the agent's config: %v", args)
			}
		}
		text := pendingAnswer(t, globalFor(t, project, ""))
		if !strings.Contains(text, "Project: "+project) {
			t.Fatalf("answer:\n%s", text)
		}
	})

	t.Run("working directory", func(t *testing.T) {
		text := pendingAnswer(t, globalFor(t, project, ""))
		if !strings.Contains(text, "Project: "+project) {
			t.Fatalf("the answer does not name the working directory's project:\n%s", text)
		}
	})

	t.Run("none", func(t *testing.T) {
		text := pendingAnswer(t, globalFor(t, home, ""))
		for _, want := range []string{"started outside any project", "named no workspace", "--project", "project's folder"} {
			if !strings.Contains(text, want) {
				t.Errorf("the answer does not say %q:\n%s", want, text)
			}
		}
		if strings.Contains(text, "Project: "+project) || strings.Contains(text, "Project: "+elsewhere) {
			t.Errorf("the answer guessed a project:\n%s", text)
		}

		// --project naming the home folder is not "no --project".
		text = pendingAnswer(t, globalFor(t, home, home))
		if !strings.Contains(text, "--project names this folder") || strings.Contains(text, "No --project was given") {
			t.Errorf("with --project set to the home folder the answer says:\n%s", text)
		}
	})
}
