package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/claudeconfig"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// cachePingers are plugins whose purpose is to send requests that keep the
// prompt cache warm.
var cachePingers = map[string]bool{"cache-maxxer": true, "claude-code-cache-warmer": true, "claude-code-cache-keep-warm": true}

// claudeChecks examines how Claude Code on this machine is set up to use
// GraphLume. It reads files only.
func claudeChecks(ctx context.Context, g *Global, home string, lookPath func(string) (string, error)) []check {
	root := g.Config().RepoRoot
	checks := []check{
		claudeStatusLineCheck(home, root, lookPath),
		claudeMCPCheck(home, root),
		claudeStaleMCPCheck(home),
		claudeToolListCheck(ctx, g),
	}
	return append(checks, claudePluginChecks(home)...)
}

// claudeStaleMCPCheck finds user-scope MCP servers whose --project folder no
// longer exists (a renamed tool, a test that registered a temporary folder):
// Claude Code starts each one in every session and reports it as failed.
func claudeStaleMCPCheck(home string) check {
	ok := check{Name: "stale MCP entries", Status: "ok", Detail: "none"}
	data, err := os.ReadFile(filepath.Join(home, ".claude.json")) //nolint:gosec // G304: the user's own Claude config
	if err != nil {
		return ok
	}
	var cfg struct {
		MCP map[string]struct {
			Args []string `json:"args"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return ok // claudeMCPCheck reports an unreadable file
	}
	var stale []string
	for name, s := range cfg.MCP {
		for i, a := range s.Args {
			dir := strings.TrimPrefix(a, "--project=")
			if a == "--project" && i+1 < len(s.Args) {
				dir = s.Args[i+1]
			} else if dir == a {
				continue
			}
			if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
				stale = append(stale, name+" ("+dir+")")
			}
		}
	}
	if len(stale) == 0 {
		return ok
	}
	sort.Strings(stale)
	return check{Name: "stale MCP entries", Status: "warn", Detail: strings.Join(stale, ", "),
		Impact: "Claude Code tries to start each one in every session and reports it as failed",
		Remedy: "remove each with 'claude mcp remove <name> -s user'"}
}

// claudeSettings are the settings files Claude Code reads here, weakest first.
func claudeSettings(home, root string) []string {
	return []string{
		filepath.Join(home, ".claude", "settings.json"),
		filepath.Join(root, ".claude", "settings.json"),
		filepath.Join(root, ".claude", "settings.local.json"),
	}
}

// claudeStatusLineCheck reads the settings files weakest first: the last one
// with a status line is the one in force (managed settings are not read).
func claudeStatusLineCheck(home, root string, lookPath func(string) (string, error)) check {
	c := check{Name: "status line", Status: "warn", Detail: "not set up", Remedy: "run 'graphlume statusline install'"}
	for _, path := range claudeSettings(home, root) {
		data, err := claudeconfig.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		var s claudeconfig.StatusLine
		var ok bool
		if err == nil {
			s, ok, err = claudeconfig.Read(data)
		}
		switch {
		case err != nil:
			return check{Name: "status line", Status: "warn", Detail: path + ": " + err.Error(), Remedy: "fix that file, then run 'graphlume doctor --claude' again"}
		case !ok:
		case !s.Ours():
			c = check{Name: "status line", Status: "ok", Detail: "another one is set in " + path}
		case s.RefreshInterval < 1:
			c = check{Name: "status line", Status: "warn", Detail: "set in " + path + " without refreshInterval",
				Impact: "the time the cache has left stands still while the session is idle",
				Remedy: "add \"refreshInterval\": 10 to statusLine in that file"}
		default:
			c = check{Name: "status line", Status: "ok", Detail: "set in " + path}
			if strings.HasPrefix(s.Command, "graphlume ") {
				if _, err := lookPath("graphlume"); err != nil {
					c.Status, c.Detail = "warn", c.Detail+", but graphlume is not on PATH"
					c.Remedy = "put graphlume on PATH, or write its full path in statusLine.command"
				}
			}
		}
	}
	return c
}

func claudeMCPCheck(home, root string) check {
	type servers struct {
		MCP map[string]json.RawMessage `json:"mcpServers"`
	}
	var user struct {
		servers
		Projects map[string]servers `json:"projects"`
	}
	for _, path := range []string{filepath.Join(home, ".claude.json"), filepath.Join(root, ".mcp.json")} {
		data, err := os.ReadFile(filepath.Clean(path))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil {
			err = json.Unmarshal(data, &user)
		}
		if err != nil {
			return check{Name: "MCP registration", Status: "warn", Detail: path + ": " + err.Error(), Remedy: "fix that file"}
		}
		_, here := user.MCP[agentMCPName]
		if _, inProject := user.Projects[root].MCP[agentMCPName]; here || inProject {
			return check{Name: "MCP registration", Status: "ok", Detail: path}
		}
	}
	return check{Name: "MCP registration", Status: "warn", Detail: "GraphLume is not registered with Claude Code", Remedy: "run 'graphlume install'"}
}

// claudeToolListCheck lists the tools as a session would be sent them, twice,
// and prints their digest: the same build and profile give the same digest on
// every repository and machine.
func claudeToolListCheck(ctx context.Context, g *Global) check {
	// The profile the project configures, which is what `serve` exposes when
	// the agent's entry names none. Listing a fixed profile reported a tool
	// count and digest no session of this project is sent.
	profile := g.Config().MCPProfile
	if profile == "" {
		profile = config.DefaultProfile
	}
	a, n, err := toolListDigest(ctx, g, profile)
	if err == nil {
		var b string
		if b, _, err = toolListDigest(ctx, g, profile); err == nil && a != b {
			err = errors.New("two servers listed different tools")
		}
	}
	if err != nil {
		return check{Name: "tool list", Status: "fail", Detail: err.Error(), Impact: "a changing tool list makes the agent's prompt cache miss"}
	}
	return check{Name: "tool list", Status: "ok", Detail: fmt.Sprintf("%d tools, %s profile, sha256 %s", n, profile, a[:16])}
}

func toolListDigest(ctx context.Context, g *Global, profile config.MCPProfile) (digest string, tools int, err error) {
	srv, stop, err := openPendingAgentServer(ctx, g, agentServerOptions{Profile: profile})
	if err != nil {
		return "", 0, err
	}
	defer stop()
	inv, err := srv.NewInvoker(ctx, "doctor")
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = inv.Close() }()
	list, err := inv.Tools(ctx)
	if err != nil {
		return "", 0, err
	}
	b, err := json.Marshal(list)
	if err != nil {
		return "", 0, err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), len(list), nil
}

// claudePluginChecks warns of an enabled plugin that keeps the cache warm.
func claudePluginChecks(home string) []check {
	dir := filepath.Join(home, ".claude")
	var installed struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	var settings struct {
		Enabled map[string]bool `json:"enabledPlugins"`
	}
	for name, into := range map[string]any{filepath.Join("plugins", "installed_plugins.json"): &installed, "settings.json": &settings} {
		data, err := os.ReadFile(filepath.Clean(filepath.Join(dir, name)))
		if err == nil {
			err = json.Unmarshal(data, into)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return []check{{Name: "cache plugins", Status: "warn", Detail: "not checked: " + filepath.Join(dir, name) + " could not be read"}}
		}
	}
	var on []string
	for id := range installed.Plugins {
		name, _, _ := strings.Cut(id, "@")
		if cachePingers[name] && settings.Enabled[id] {
			on = append(on, id)
		}
	}
	if len(on) == 0 {
		return nil
	}
	sort.Strings(on)
	return []check{{Name: "cache plugins", Status: "warn", Detail: "enabled: " + strings.Join(on, ", "),
		Impact: "they send requests to keep the cache warm, so the time left GraphLume shows can be extended by a request you did not make",
		Remedy: "disable the plugin if you did not mean to pay for those requests"}}
}
