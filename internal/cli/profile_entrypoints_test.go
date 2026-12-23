package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
)

// profileClients are clients with a profile of their own and clients without
// one, each with the file its entry is written to under home.
var profileClients = []struct {
	name string
	file []string
	key  string
	want string // the profile its entry names when the user named none
}{
	{"Cursor", []string{".cursor", "mcp.json"}, "mcpServers", "standard"},
	{"Gemini CLI", []string{".gemini", "settings.json"}, "mcpServers", "compact"},
	{"Windsurf", []string{".codeium", "windsurf", "mcp_config.json"}, "mcpServers", "compact"},
	{"Claude Code", []string{".claude.json"}, "mcpServers", ""},
	{"Kiro", []string{".kiro", "settings", "mcp.json"}, "mcpServers", ""},
}

// writtenEntries runs one command that registers the MCP server, on a
// machine where every client of profileClients is installed, and returns the
// arguments each client's entry got, with the project's path taken out.
func writtenEntries(t *testing.T, args ...string) map[string][]string {
	t.Helper()
	home := isolateHome(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	var names []string
	for _, c := range profileClients {
		names = append(names, c.name)
		p := filepath.Join(append([]string{home}, c.file...)...)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// setup reports steps that are not this test's (a hook, a rules file) by
	// its exit code; what it wrote for the clients is read below.
	out, err := run(t, root, append(args, "--client", strings.Join(names, ","))...)
	got := map[string][]string{}
	for _, c := range profileClients {
		b, rerr := os.ReadFile(filepath.Join(append([]string{home}, c.file...)...))
		if rerr != nil {
			t.Fatalf("%v: %s: %v", args, c.name, rerr)
		}
		var doc map[string]map[string]struct {
			Args []string `json:"args"`
		}
		_ = json.Unmarshal(b, &doc)
		entry, ok := doc[c.key][agentMCPName]
		if !ok {
			t.Fatalf("%v wrote no entry for %s (err %v):\n%s\n%s", args, c.name, err, b, out)
		}
		for i, a := range entry.Args {
			entry.Args[i] = strings.ReplaceAll(a, root, "<root>")
		}
		got[c.name] = entry.Args
	}
	return got
}

// profileOf is the profile an entry's arguments name, "" for none.
func profileOf(args []string) string {
	for i, a := range args {
		if a == "--profile" && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// TOK F4: a client's entry is the same whichever command wrote it. init and
// setup pinned --profile minimal on every client, which install does not, so
// Cursor got 8 tools from one command and 21 from the other.
func TestEveryEntryPointWritesTheSameProfile(t *testing.T) {
	entryPoints := map[string][]string{
		"install": {"install"},
		"init":    {"init"},
		"setup":   {"setup"},
	}
	for _, asked := range []string{"", "full", "minimal"} {
		var flag []string
		if asked != "" {
			flag = []string{"--profile", asked}
		}
		written := map[string]map[string][]string{}
		for name, args := range entryPoints {
			written[name] = writtenEntries(t, append(append([]string{}, args...), flag...)...)
		}
		for _, c := range profileClients {
			want := c.want
			if asked != "" {
				want = asked // what the user asked for wins, for every client
			}
			for name := range entryPoints {
				got := written[name][c.name]
				if p := profileOf(got); p != want {
					t.Errorf("--profile %q: %s wrote profile %q for %s, want %q", asked, name, p, c.name, want)
				}
				if a, b := strings.Join(got, " "), strings.Join(written["install"][c.name], " "); a != b {
					t.Errorf("--profile %q, %s: %s wrote\n  %s\ninstall wrote\n  %s", asked, c.name, name, a, b)
				}
			}
		}
	}
}

// The one function every command asks.
func TestEntryProfile(t *testing.T) {
	for _, c := range []struct {
		client config.MCPProfile
		asked  string
		want   config.MCPProfile
	}{
		{"", "", ""}, // nothing named: serve's own default, minimal
		{config.MCPStandard, "", config.MCPStandard},
		{config.MCPCompact, "", config.MCPCompact},
		{"", "full", config.MCPFull},
		{config.MCPStandard, "minimal", config.MCPMinimal},
		{config.MCPCompact, "full", config.MCPFull},
	} {
		if got := entryProfile(mcpClient{DefaultProfile: c.client}, c.asked); got != c.want {
			t.Errorf("client default %q, asked %q: %q, want %q", c.client, c.asked, got, c.want)
		}
	}
	// With nothing named the server decides, and it decides minimal.
	if config.DefaultProfile != config.MCPMinimal || config.Defaults().MCPProfile != config.MCPMinimal {
		t.Errorf("the default profile is %q", config.DefaultProfile)
	}
}
