package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
)

func listing(t *testing.T, srv *devmcp.Server) string {
	t.Helper()
	inv, err := srv.NewInvoker(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inv.Close() }()
	tools, err := inv.Tools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(tools)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// What an agent is sent before its first question is the same whatever the
// repository holds, and whether or not it has an index yet.
func TestToolListDoesNotDependOnTheIndex(t *testing.T) {
	isolateHome(t)
	// One project of each kind, indexed once and opened under every profile:
	// opening a server changes nothing its tool list is read from.
	roots := map[string]string{}
	for _, kind := range []string{"go", "python", "no index"} {
		root := isolate(t)
		file, body := "main.go", "package main\n\nfunc main() {}\n"
		if kind == "python" {
			file, body = "app.py", "def handler():\n    return 1\n"
		}
		if err := os.WriteFile(filepath.Join(root, file), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if kind != "no index" {
			for _, args := range [][]string{{"init"}, {"index"}} {
				if out, err := run(t, root, args...); err != nil {
					t.Fatalf("%v: %v\n%s", args, err, out)
				}
			}
		}
		roots[kind] = root
	}
	for _, p := range []config.MCPProfile{config.MCPCompact, config.MCPMinimal, config.MCPStandard, config.MCPFull} {
		var want string
		for _, kind := range []string{"go", "python", "no index"} {
			root := roots[kind]
			open := openPendingAgentServer
			if kind != "no index" {
				open = openAgentServer
			}
			g := &Global{Project: root, Quiet: true}
			cfg, err := config.Load(root)
			if err != nil {
				t.Fatal(err)
			}
			g.cfg = cfg
			srv, stop, err := open(context.Background(), g, agentServerOptions{Profile: p})
			if err != nil {
				t.Fatalf("%s, %s: %v", p, kind, err)
			}
			got := listing(t, srv)
			stop()
			if want == "" {
				want = got
			} else if got != want {
				t.Errorf("%s: the tool list of the %s project differs (%d bytes, want %d)", p, kind, len(got), len(want))
			}
		}
	}
}
