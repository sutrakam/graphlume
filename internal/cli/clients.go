package cli

// The coding agents `graphlume install` can register GraphLume with.
//
// Each client stores its MCP servers in its own file and shape, so a client is
// described by where its user-level config lives and which writer understands
// it. Every writer merges: the file belongs to the user, holds other servers
// and settings, and is never rewritten wholesale. A file a writer cannot parse
// safely (for example JSON with comments) is reported as needing a manual step,
// never overwritten.
//
// Paths and shapes come from each vendor's own documentation; the Docs field
// records where. Clients whose config path is not documented, or that are only
// configured through a UI or their own CLI, are listed in manualClients with the
// exact step instead of a path.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sutrakam/graphlume/internal/claudeconfig"
	"github.com/sutrakam/graphlume/internal/config"
	devmcp "github.com/sutrakam/graphlume/internal/mcp"
	"gopkg.in/yaml.v3"
)

// clientFormat is the shape of a client's config file.
type clientFormat int

const (
	// fmtJSONMap: a JSON object under Key maps server name to an entry.
	fmtJSONMap clientFormat = iota
	// fmtCodexTOML: Codex's config.toml, one [mcp_servers.<name>] table.
	fmtCodexTOML
	// fmtGooseYAML: Goose's config.yaml, one entry under `extensions`.
	fmtGooseYAML
	// fmtContinueYAML: a standalone Continue MCP file owned by GraphLume.
	fmtContinueYAML
)

// mcpClient is one coding agent and the user-level file GraphLume writes.
type mcpClient struct {
	Name   string
	Path   string
	Format clientFormat
	// Key is the top-level JSON key for fmtJSONMap (mcpServers, servers, ...).
	Key string
	// Entry builds the value stored under the server name for fmtJSONMap.
	Entry func(agentServerSpec) map[string]any
	// DetectDirs and DetectBins say the client is installed when any one
	// exists. The config file existing always counts.
	DetectDirs []string
	DetectBins []string
	// OnlyIfExists: update this file when it is already there, never create
	// it. Used for paths a client has moved away from.
	OnlyIfExists bool
	// GUI: a desktop app, started by the system with its own PATH, which
	// rarely holds the folder `graphlume` lives in. Its user-level entry
	// names the executable by absolute path.
	GUI bool
	// ToolLimit is the most tools the client accepts from servers (0: none
	// known). Over it the client drops tools or refuses the server, so a
	// profile with more is warned about. DefaultProfile is the profile its
	// entry names when `install` is not given one.
	ToolLimit int
	// WorkspaceVar is what the client replaces with the project's folder in a
	// project-level entry, for one that starts servers somewhere else. The
	// committed file then names the project and no path of this machine.
	WorkspaceVar string
	// Hook registers the read and search interception in the client's own
	// settings file; nil when GraphLume has none for the client.
	Hook           *clientHook
	DefaultProfile config.MCPProfile
	Docs           string
}

// manualClient is an agent whose MCP config is set through its own CLI or UI,
// or whose file path is not documented. GraphLume prints the step.
type manualClient struct {
	Name string
	Step func(agentServerSpec) string
	Docs string
}

// stdioEntry is the common {command, args} entry.
func stdioEntry(s agentServerSpec) map[string]any {
	e := map[string]any{"command": s.Command}
	if len(s.Args) > 0 {
		e["args"] = s.Args
	}
	return e
}

// typedStdioEntry adds "type": "stdio", which VS Code requires.
func typedStdioEntry(s agentServerSpec) map[string]any {
	e := stdioEntry(s)
	e["type"] = "stdio"
	return e
}

// copilotCLIEntry is GitHub Copilot CLI's shape: it needs type "local" and an
// explicit tool allow-list.
func copilotCLIEntry(s agentServerSpec) map[string]any {
	e := stdioEntry(s)
	e["type"] = "local"
	e["tools"] = []string{"*"}
	return e
}

// kiloEntry is Kilo Code's shape: the command and its arguments as one array.
func kiloEntry(s agentServerSpec) map[string]any {
	return map[string]any{
		"type":    "local",
		"command": append([]string{s.Command}, s.Args...),
		"enabled": true,
	}
}

// appData returns %APPDATA% on Windows, falling back to the default location.
func appData(home string) string {
	if v := os.Getenv("APPDATA"); v != "" {
		return v
	}
	return filepath.Join(home, "AppData", "Roaming")
}

// vsCodeUserDir is VS Code's user settings directory.
func vsCodeUserDir(home string) string {
	switch runtime.GOOS {
	case "windows":
		return filepath.Join(appData(home), "Code", "User")
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "Code", "User")
	default:
		return filepath.Join(xdgConfig(home), "Code", "User")
	}
}

// xdgConfig is $XDG_CONFIG_HOME or ~/.config.
func xdgConfig(home string) string {
	if v := os.Getenv("XDG_CONFIG_HOME"); v != "" {
		return v
	}
	return filepath.Join(home, ".config")
}

// kimiHome is $KIMI_CODE_HOME or ~/.kimi-code.
func kimiHome(home string) string {
	if v := os.Getenv("KIMI_CODE_HOME"); v != "" {
		return v
	}
	return filepath.Join(home, ".kimi-code")
}

// codexHome is $CODEX_HOME or ~/.codex.
func codexHome(home string) string {
	if v := os.Getenv("CODEX_HOME"); v != "" {
		return v
	}
	return filepath.Join(home, ".codex")
}

// mcpClients lists every client GraphLume can configure by writing a file,
// for this operating system. root is the repository, for project-scoped files.
func mcpClients(home, root string) []mcpClient {
	win := runtime.GOOS == "windows"
	cfg := xdgConfig(home)

	devinDir := filepath.Join(cfg, "devin")
	gooseFile := filepath.Join(cfg, "goose", "config.yaml")
	if win {
		devinDir = filepath.Join(appData(home), "devin")
		gooseFile = filepath.Join(appData(home), "Block", "goose", "config", "config.yaml")
	}

	clients := []mcpClient{
		{Name: "Amp", Path: filepath.Join(cfg, "amp", "settings.json"), Format: fmtJSONMap, Key: "amp.mcpServers", Entry: stdioEntry,
			DetectBins: []string{"amp"}, Docs: "https://ampcode.com/docs/customize/mcp"},
		{Name: "Antigravity", GUI: true, Path: filepath.Join(home, ".gemini", "config", "mcp_config.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectDirs: []string{filepath.Join(home, ".gemini", "config"), filepath.Join(home, ".gemini", "antigravity")}, Docs: "https://antigravity.google/docs/mcp"},
		{Name: "Antigravity (earlier path)", GUI: true, Path: filepath.Join(home, ".gemini", "antigravity", "mcp_config.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			OnlyIfExists: true, Docs: "https://antigravity.google/docs/mcp"},
		{Name: "Augment (Auggie)", Path: filepath.Join(home, ".augment", "settings.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectBins: []string{"auggie"}, Docs: "https://docs.augmentcode.com/cli/integrations"},
		{Name: "Claude Code", Path: filepath.Join(home, ".claude.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectDirs: []string{filepath.Join(home, ".claude")}, DetectBins: []string{"claude"}, Docs: "https://code.claude.com/docs/en/mcp"},
		{Name: "Claude Code (this project)", Path: filepath.Join(root, ".mcp.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectDirs: []string{filepath.Join(root, ".claude"), filepath.Join(root, ".mcp.json"), filepath.Join(home, ".claude")}, DetectBins: []string{"claude"}, Docs: "https://code.claude.com/docs/en/mcp"},
		{Name: "Claude Desktop", GUI: true, Path: claudeDesktopPath(home), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			Docs: "https://modelcontextprotocol.io/docs/develop/connect-local-servers"},
		{Name: "Cline CLI", Path: filepath.Join(home, ".cline", "data", "settings", "cline_mcp_settings.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectDirs: []string{filepath.Join(home, ".cline")}, DetectBins: []string{"cline"}, Docs: "https://docs.cline.bot/mcp/configuring-mcp-servers"},
		{Name: "Codex CLI", Path: filepath.Join(codexHome(home), "config.toml"), Format: fmtCodexTOML,
			DetectDirs: []string{codexHome(home)}, DetectBins: []string{"codex"}, Docs: "https://learn.chatgpt.com/docs/extend/mcp?surface=cli"},
		{Name: "Continue (this project)", Path: filepath.Join(root, ".continue", "mcpServers", "graphlume.yaml"), Format: fmtContinueYAML,
			DetectDirs: []string{filepath.Join(root, ".continue"), filepath.Join(home, ".continue")}, DefaultProfile: config.MCPCompact, Docs: "https://docs.continue.dev/customize/deep-dives/mcp"},
		{Name: "Codebuff", Path: filepath.Join(home, ".agents", "mcp.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectBins: []string{"codebuff"}, Docs: "https://www.codebuff.com/docs/tips/mcp-servers"},
		{Name: "CodeBuddy CLI", Path: filepath.Join(home, ".codebuddy", "mcp.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectDirs: []string{filepath.Join(home, ".codebuddy")}, DetectBins: []string{"codebuddy"}, Docs: "https://www.workbuddy.ai/docs/cli/mcp"},
		{Name: "Copilot CLI", Path: filepath.Join(home, ".copilot", "mcp-config.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: copilotCLIEntry,
			DetectDirs: []string{filepath.Join(home, ".copilot")}, DetectBins: []string{"copilot"}, Docs: "https://docs.github.com/en/copilot/how-tos/copilot-cli/customize-copilot/add-mcp-servers"},
		{Name: "Cursor", Path: filepath.Join(home, ".cursor", "mcp.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			ToolLimit: cursorToolLimit, DefaultProfile: config.MCPStandard, Docs: "https://cursor.com/docs/context/mcp"},
		{Name: "Cursor (this project)", Path: filepath.Join(root, ".cursor", "mcp.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectDirs: []string{filepath.Join(root, ".cursor")}, WorkspaceVar: "${workspaceFolder}", ToolLimit: cursorToolLimit, DefaultProfile: config.MCPStandard, Docs: "https://cursor.com/docs/context/mcp"},
		{Name: "Devin Desktop", Path: filepath.Join(devinDir, "mcp_config.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectBins: []string{"devin"}, Docs: "https://docs.devin.ai/windsurf/plugins/cascade/mcp.md"},
		{Name: "Factory Droid", Path: filepath.Join(home, ".factory", "mcp.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectDirs: []string{filepath.Join(home, ".factory")}, DetectBins: []string{"droid"},
			Hook: &clientHook{Path: filepath.Join(home, ".factory", "settings.json"), Matcher: "Read|Grep"}, Docs: "https://docs.factory.com/cli/configuration/mcp"},
		{Name: "Gemini CLI", Path: filepath.Join(home, ".gemini", "settings.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectBins: []string{"gemini"}, DefaultProfile: config.MCPCompact, Docs: "https://geminicli.com/docs/tools/mcp-server/"},
		{Name: "Goose", GUI: true, Path: gooseFile, Format: fmtGooseYAML,
			DetectBins: []string{"goose"}, DefaultProfile: config.MCPCompact, Docs: "https://goose-docs.ai/docs/guides/config-files"},
		{Name: "Junie (JetBrains)", GUI: true, Path: filepath.Join(home, ".junie", "mcp", "mcp.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectDirs: []string{filepath.Join(home, ".junie")}, Docs: "https://junie.jetbrains.com/docs/junie-cli-mcp-configuration.html"},
		{Name: "Kilo Code", Path: filepath.Join(cfg, "kilo", "kilo.json"), Format: fmtJSONMap, Key: "mcp", Entry: kiloEntry,
			DetectBins: []string{"kilo"}, Docs: "https://kilo.ai/docs/features/mcp/using-mcp-in-kilo-code"},
		{Name: "Kimi Code CLI", Path: filepath.Join(kimiHome(home), "mcp.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectDirs: []string{kimiHome(home)}, Docs: "https://www.kimi.com/code/docs/en/kimi-code-cli/customization/mcp.html"},
		{Name: "Kiro", Path: filepath.Join(home, ".kiro", "settings", "mcp.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectDirs: []string{filepath.Join(home, ".kiro")}, DetectBins: []string{"kiro-cli"}, Docs: "https://kiro.dev/docs/mcp/configuration/"},
		{Name: "LM Studio", GUI: true, Path: filepath.Join(home, ".lmstudio", "mcp.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectDirs: []string{filepath.Join(home, ".lmstudio")}, DefaultProfile: config.MCPCompact, Docs: "https://lmstudio.ai/docs/app/mcp"},
		{Name: "mcphub.nvim (Neovim: avante, CodeCompanion)", Path: filepath.Join(cfg, "mcphub", "servers.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectDirs: []string{filepath.Join(cfg, "mcphub")}, Docs: "https://ravitemer.github.io/mcphub.nvim/mcp/servers_json.html"},
		{Name: "Qoder CLI", Path: filepath.Join(home, ".qoder", "settings.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectDirs: []string{filepath.Join(home, ".qoder")}, DetectBins: []string{"qoder"}, Docs: "https://docs.qoder.com/cli/mcp-servers"},
		{Name: "Qwen Code", Path: filepath.Join(home, ".qwen", "settings.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectDirs: []string{filepath.Join(home, ".qwen")}, DetectBins: []string{"qwen"}, Docs: "https://qwenlm.github.io/qwen-code-docs/en/users/features/mcp/"},
		{Name: "Tabnine CLI", Path: filepath.Join(home, ".tabnine", "agent", "settings.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectDirs: []string{filepath.Join(home, ".tabnine", "agent")}, DetectBins: []string{"tabnine"}, Docs: "https://docs.tabnine.com/main/getting-started/tabnine-cli/features/mcp-server-config"},
		{Name: "VS Code (Copilot)", Path: filepath.Join(vsCodeUserDir(home), "mcp.json"), Format: fmtJSONMap, Key: "servers", Entry: typedStdioEntry,
			Docs: "https://code.visualstudio.com/docs/agents/reference/mcp-configuration"},
		{Name: "VS Code (this project)", Path: filepath.Join(root, ".vscode", "mcp.json"), Format: fmtJSONMap, Key: "servers", Entry: typedStdioEntry,
			DetectDirs: []string{filepath.Join(root, ".vscode")}, Docs: "https://code.visualstudio.com/docs/agents/reference/mcp-configuration"},
		{Name: "Warp", Path: filepath.Join(home, ".warp", ".mcp.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DetectDirs: []string{filepath.Join(home, ".warp")}, Docs: "https://docs.warp.dev/agent-platform/warp-agents/agent-context/mcp"},
		{Name: "Windsurf", Path: filepath.Join(home, ".codeium", "windsurf", "mcp_config.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DefaultProfile: config.MCPCompact, Docs: "https://docs.devin.ai/windsurf/plugins/cascade/mcp.md"},
		{Name: "Windsurf Next", Path: filepath.Join(home, ".codeium", "windsurf-next", "mcp_config.json"), Format: fmtJSONMap, Key: "mcpServers", Entry: stdioEntry,
			DefaultProfile: config.MCPCompact, Docs: "https://docs.devin.ai/windsurf/plugins/cascade/mcp.md"},
	}
	if !win {
		// Zed documents ~/.config/zed/settings.json; its Windows path is not
		// documented, so it is left to the manual step there.
		clients = append(clients, mcpClient{Name: "Zed", Path: filepath.Join(home, ".config", "zed", "settings.json"), Format: fmtJSONMap, Key: "context_servers", Entry: stdioEntry,
			DefaultProfile: config.MCPCompact, Docs: "https://zed.dev/docs/ai/mcp"})
	}
	if win {
		clients = append(clients, mcpClient{Name: "Visual Studio", Path: filepath.Join(home, ".mcp.json"), Format: fmtJSONMap, Key: "servers", Entry: typedStdioEntry,
			DetectDirs: []string{filepath.Join(appData(home), "Microsoft", "VisualStudio")}, Docs: "https://learn.microsoft.com/en-us/visualstudio/ide/mcp-servers"})
	}
	return clients
}

// manualClients are configured through their own CLI or UI. Their steps are
// printed by `graphlume agent` and `graphlume install --list`.
func manualClients() []manualClient {
	args := func(s agentServerSpec) string { return shellJoin(append([]string{s.Command}, s.Args...)) }
	return []manualClient{
		{Name: "Amazon Q Developer CLI", Docs: "https://docs.aws.amazon.com/amazonq/latest/qdeveloper-ug/command-line-mcp-config-CLI.html",
			Step: func(s agentServerSpec) string {
				return fmt.Sprintf("q mcp add --name %s --command %s --args %s", shellWord(s.Name), shellWord(s.Command), shellWord(jsonArray(s.Args)))
			}},
		{Name: "Cline (VS Code extension)", Docs: "https://docs.cline.bot/mcp/configuring-mcp-servers",
			Step: func(s agentServerSpec) string {
				return "MCP Servers > Configure, then add to mcpServers: " + string(mustJSON(map[string]any{s.Name: stdioEntry(s)}))
			}},
		{Name: "JetBrains AI Assistant", Docs: "https://www.jetbrains.com/help/ai-assistant/mcp.html",
			Step: func(s agentServerSpec) string {
				return "Settings > Tools > AI Assistant > Model Context Protocol, add as JSON: " + string(mustJSON(map[string]any{"mcpServers": map[string]any{s.Name: stdioEntry(s)}}))
			}},
		{Name: "Crush", Docs: "https://github.com/charmbracelet/crush/blob/main/docs/config/README.md",
			Step: func(s agentServerSpec) string {
				parts := []string{"crush mcp add", shellWord(s.Name), "--type stdio --command", shellWord(s.Command)}
				for _, a := range s.Args {
					parts = append(parts, "--args", shellWord(a))
				}
				return strings.Join(parts, " ")
			}},
		{Name: "Jan", Docs: "https://www.jan.ai/docs/agent/cli",
			Step: func(s agentServerSpec) string {
				parts := []string{"jan cli mcp add", shellWord(s.Name), "--command", shellWord(s.Command)}
				for _, a := range s.Args {
					parts = append(parts, "--arg", shellWord(a))
				}
				return strings.Join(append(parts, "--active"), " ")
			}},
		{Name: "Eclipse (Copilot)", Docs: "https://github.blog/changelog/2025-05-16-agent-mode-and-mcp-support-for-copilot-in-jetbrains-eclipse-and-xcode-now-in-public-preview/",
			Step: func(s agentServerSpec) string {
				return "Preferences > GitHub Copilot > MCP, paste: " + string(mustJSON(map[string]any{"servers": map[string]any{s.Name: typedStdioEntry(s)}}))
			}},
		{Name: "OpenCode", Docs: "https://opencode.ai/docs/mcp-servers/",
			Step: func(s agentServerSpec) string {
				return fmt.Sprintf("opencode mcp add %s --global -- %s", shellWord(s.Name), args(s))
			}},
		{Name: "Qoder, Lingma, CodeBuddy and Trae IDEs", Docs: "https://docs.qoder.com/user-guide/chat/model-context-protocol",
			Step: func(s agentServerSpec) string {
				return "Settings > MCP > Add (manual / raw JSON), paste: " + string(mustJSON(map[string]any{"mcpServers": map[string]any{s.Name: stdioEntry(s)}}))
			}},
		{Name: "Raycast, Msty, Cherry Studio, 5ire", Docs: "https://manual.raycast.com/ai/model-context-protocol",
			Step: func(s agentServerSpec) string {
				return "add a stdio server in the app's MCP settings: command " + shellWord(s.Command) + ", arguments " + shellJoin(s.Args)
			}},
		{Name: "Roo Code", Docs: "https://roocodeinc.github.io/Roo-Code/features/mcp/using-mcp-in-roo",
			Step: func(s agentServerSpec) string {
				return "add to .roo/mcp.json in the project: " + string(mustJSON(map[string]any{"mcpServers": map[string]any{s.Name: stdioEntry(s)}}))
			}},
	}
}

func jsonArray(v []string) string { return string(mustJSON(v)) }

// shellWord makes s one word for a POSIX shell. Words made only of safe
// characters are returned as they are, so typical commands stay readable;
// anything else is wrapped in single quotes with embedded quotes escaped.
func shellWord(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("-_./:=@%+,", r)
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// shellJoin quotes each word and joins them with spaces.
func shellJoin(words []string) string {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = shellWord(w)
	}
	return strings.Join(q, " ")
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return b
}

// clientInstalled reports whether the client appears to be on this machine.
func clientInstalled(c mcpClient) bool {
	if _, err := os.Stat(c.Path); err == nil {
		return true
	}
	if c.OnlyIfExists {
		return false
	}
	dirs := c.DetectDirs
	if len(dirs) == 0 && len(c.DetectBins) == 0 {
		parent := filepath.Dir(c.Path)
		if !isSharedConfigParent(parent) {
			dirs = []string{parent}
		}
	}
	for _, d := range dirs {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			return true
		}
	}
	for _, b := range c.DetectBins {
		if _, err := exec.LookPath(b); err == nil {
			return true
		}
	}
	return false
}

func isSharedConfigParent(dir string) bool {
	base := filepath.Base(dir)
	if base == "." || base == "/" || base == ".config" || base == "Application Support" {
		return true
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.Clean(dir) == filepath.Clean(home) {
		return true
	}
	return false
}

// isProjectScoped returns true if the client configuration file lives within the project root.
//
// The client's own identity decides, not where its file happens to be: a
// path test alone made every global config (~/.claude.json, ~/.codex/...) look
// "project-scoped" when the project root was the home directory or one of its
// ancestors, so `clean` run from ~ unregistered GraphLume from every agent.
func isProjectScoped(c mcpClient, root string) bool {
	if !strings.HasSuffix(c.Name, projectScopedSuffix) {
		return false
	}
	cleanRoot := filepath.Clean(root)
	cleanPath := filepath.Clean(c.Path)
	return strings.HasPrefix(cleanPath, cleanRoot+string(filepath.Separator))
}

// readClientConfig reads c's config file. A project-scoped one is a file of
// the repository, which can commit it as a link to /dev/zero or a pipe, so it
// is read as a settings file: a regular file of bounded size or an error. A
// user-level file is the user's own and is read whole; ~/.claude.json keeps
// per-project history and has no useful ceiling.
func readClientConfig(c mcpClient, root string) ([]byte, error) {
	if isProjectScoped(c, root) {
		return claudeconfig.ReadFile(c.Path)
	}
	return os.ReadFile(c.Path) // #nosec G304 -- path comes from the fixed client list
}

// cursorToolLimit is the number of MCP tools Cursor uses across all servers.
const cursorToolLimit = 40

// specProfile is the profile the spec's serve arguments name, or "".
func specProfile(spec agentServerSpec) string {
	for i, a := range spec.Args {
		if a == "--profile" && i+1 < len(spec.Args) {
			return spec.Args[i+1]
		}
		if v, ok := strings.CutPrefix(a, "--profile="); ok {
			return v
		}
	}
	return ""
}

// entryProfile is the profile the entry written for client c names, and the
// one place it is decided, whichever command writes the entry (install, init,
// setup, and init's dry run): the profile the user asked for on the command
// line, else the client's own (Cursor takes 40 tools from all its servers, so
// it gets standard; a client that defers tool loading gets compact), else
// none. An entry that names none starts `serve` with config.DefaultProfile,
// minimal, or with mcp.profile when .graphlume.yml sets one.
//
// asked is "" when the user named no profile. A command whose --profile flag
// has a default passes "" unless the flag was given (askedProfile).
func entryProfile(c mcpClient, asked string) config.MCPProfile {
	if asked != "" {
		return config.MCPProfile(asked)
	}
	return c.DefaultProfile
}

// askedProfile is the profile named on cmd's command line, "" when --profile
// was not given: init and setup show minimal as the flag's default, which is
// what the user gets, not something they asked every client to be pinned to.
func askedProfile(cmd *cobra.Command, value string) string {
	if cmd == nil || !cmd.Flags().Changed("profile") {
		return ""
	}
	return value
}

// serverSpec is the launch every command registers for the project at root:
// the profile only when the user asked for one, so entryProfile can give each
// client its own.
func serverSpec(root, asked string) agentServerSpec {
	args := []string{"--project", root, "serve"}
	if asked != "" {
		args = append(args, "--profile", asked)
	}
	args = append(args, "--audit-log", filepath.Join(root, IndexDir, "audit.jsonl"))
	return agentServerSpec{Name: agentMCPName, Command: "graphlume", Args: args}
}

// withProfile returns spec naming profile, after `serve`.
func withProfile(spec agentServerSpec, profile config.MCPProfile) agentServerSpec {
	args := make([]string, 0, len(spec.Args)+2)
	done := false
	for _, a := range spec.Args {
		args = append(args, a)
		if a == "serve" && !done {
			args = append(args, "--profile", string(profile))
			done = true
		}
	}
	if !done {
		return spec
	}
	spec.Args = args
	return spec
}

// toolLimitWarning says so when profile exposes more tools than the client
// takes, or "" when it fits or the client has no known limit. An empty profile
// is the default one.
func toolLimitWarning(c mcpClient, profile string) string {
	if c.ToolLimit == 0 {
		return ""
	}
	p := config.MCPProfile(profile)
	if p == "" {
		p = config.DefaultProfile
	}
	n := devmcp.ProfileToolCount(p)
	if n <= c.ToolLimit {
		return ""
	}
	return fmt.Sprintf("profile %q exposes up to %d tools, over this client's limit of %d: use --profile standard", p, n, c.ToolLimit)
}

// projectScopedSuffix marks the clients whose config file lives in the
// project ("Claude Code (this project)").
const projectScopedSuffix = "(this project)"

// mergeClientConfig returns the client's config with GraphLume registered,
// leaving every other server and setting as it was.
func mergeClientConfig(c mcpClient, existing []byte, spec agentServerSpec) ([]byte, error) {
	switch c.Format {
	case fmtJSONMap:
		return mergeJSONKey(existing, c.Key, spec.Name, c.Entry(spec))
	case fmtCodexTOML:
		return mergeCodexTOML(existing, spec), nil
	case fmtGooseYAML:
		return mergeGooseYAML(existing, spec)
	case fmtContinueYAML:
		return continueYAML(spec)
	}
	return nil, fmt.Errorf("unknown config format")
}

// managedArgs are the serve flags install writes itself, each with a value.
var managedArgs = []string{"--profile", "--project", "--audit-log"}

// keepUserSettings carries what the user added to an existing GraphLume entry
// into the one install writes: every member install does not set (env, cwd,
// a timeout, an allow-list), and every argument after `serve` that is not
// one install manages. Install replaced the entry whole, so an "env" or a
// "--custom-flag" the user had added was lost on every run. Install's own
// members (command, args, type) are its own; a file that is not plain JSON is
// left to SetNested, which keeps everything but the entry.
func keepUserSettings(existing []byte, key, name string, entry map[string]any) map[string]any {
	if len(bytes.TrimSpace(existing)) == 0 {
		return entry
	}
	var doc map[string]any
	if json.Unmarshal(existing, &doc) != nil {
		return entry
	}
	servers, _ := doc[key].(map[string]any)
	prev, _ := servers[name].(map[string]any)
	if prev == nil {
		return entry
	}
	out := make(map[string]any, len(entry)+len(prev))
	for k, v := range prev {
		if _, ours := entry[k]; !ours && k != "args" {
			out[k] = v
		}
	}
	for k, v := range entry {
		out[k] = v
	}
	ours, okOurs := entry["args"].([]string)
	theirs, okTheirs := prev["args"].([]any)
	if !okTheirs || !okOurs {
		return out
	}
	have := make(map[string]bool, len(ours))
	for _, a := range ours {
		have[a] = true
	}
	merged := append([]string(nil), ours...)
	for i := 0; i < len(theirs); i++ {
		a, isString := theirs[i].(string)
		if !isString || (i == 0 && a == "serve") {
			continue
		}
		if slices.Contains(managedArgs, a) {
			i++ // and its value
			continue
		}
		if f, _, hasValue := strings.Cut(a, "="); hasValue && slices.Contains(managedArgs, f) {
			continue
		}
		if !have[a] {
			merged = append(merged, a)
		}
	}
	out["args"] = merged
	return out
}

// mergeJSONKey inserts entry under doc[key][name]. Only that member is
// edited (claudeconfig.SetNested): every other byte of the file, key order and
// number literals included, stays as it was.
func mergeJSONKey(existing []byte, key, name string, entry map[string]any) ([]byte, error) {
	return claudeconfig.SetNested(existing, key, name, keepUserSettings(existing, key, name, entry))
}

// mergeGooseYAML sets extensions.<name> in Goose's config.yaml. The document is
// edited as a YAML node tree, so other keys and comments survive.
func mergeGooseYAML(existing []byte, spec agentServerSpec) ([]byte, error) {
	var doc yaml.Node
	if len(bytes.TrimSpace(existing)) > 0 {
		if err := yaml.Unmarshal(existing, &doc); err != nil {
			return nil, fmt.Errorf("existing config is not valid YAML; refusing to rewrite it: %w", err)
		}
	}
	if doc.Kind != 0 && (len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode) {
		return nil, fmt.Errorf("existing config is not a YAML mapping; refusing to rewrite it")
	}
	if out, ok := mergeGooseText(existing, spec); ok {
		return out, nil
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("existing config is not a YAML mapping; refusing to rewrite it")
	}
	ext := mappingValue(root, "extensions")
	if ext == nil {
		ext = &yaml.Node{Kind: yaml.MappingNode}
		root.Content = append(root.Content, yamlScalar("extensions"), ext)
	}
	if ext.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("existing extensions is not a mapping; refusing to rewrite it")
	}
	argNodes := make([]*yaml.Node, len(spec.Args))
	for i, a := range spec.Args {
		argNodes[i] = yamlScalar(a)
	}
	entry := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
		yamlScalar("type"), yamlScalar("stdio"),
		yamlScalar("name"), yamlScalar(spec.Name),
		yamlScalar("cmd"), yamlScalar(spec.Command),
		yamlScalar("args"), {Kind: yaml.SequenceNode, Content: argNodes},
		yamlScalar("enabled"), {Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"},
		yamlScalar("timeout"), {Kind: yaml.ScalarNode, Tag: "!!int", Value: "300"},
	}}
	setMappingValue(ext, spec.Name, entry)

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, fmt.Errorf("encode config: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("encode config: %w", err)
	}
	return buf.Bytes(), nil
}

// continueYAML is a standalone Continue MCP file. GraphLume owns this file,
// so it is written whole.
func continueYAML(spec agentServerSpec) ([]byte, error) {
	doc := map[string]any{
		"name":    "GraphLume",
		"version": "0.0.1",
		"schema":  "v1",
		"mcpServers": []map[string]any{{
			"name":    spec.Name,
			"type":    "stdio",
			"command": spec.Command,
			"args":    spec.Args,
		}},
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("encode config: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("encode config: %w", err)
	}
	return buf.Bytes(), nil
}

func yamlScalar(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Value: v} }

// mappingValue returns the value node for key in a mapping node, or nil.
func mappingValue(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// setMappingValue replaces or appends key in a mapping node.
func setMappingValue(m *yaml.Node, key string, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = v
			return
		}
	}
	m.Content = append(m.Content, yamlScalar(key), v)
}

// unmergeClientConfig returns the client's config with the specified server removed,
// leaving every other server and setting as it was.
func unmergeClientConfig(c mcpClient, existing []byte, name string) ([]byte, bool, error) {
	switch c.Format {
	case fmtJSONMap:
		return unmergeJSONKey(existing, c.Key, name)
	case fmtCodexTOML:
		return unmergeCodexTOML(existing, name)
	case fmtGooseYAML:
		return unmergeGooseYAML(existing, name)
	case fmtContinueYAML:
		return unmergeContinueYAML(existing, name)
	}
	return nil, false, fmt.Errorf("unknown config format")
}

func unmergeJSONKey(existing []byte, key, name string) ([]byte, bool, error) {
	return claudeconfig.RemoveNested(existing, key, name)
}

func unmergeGooseYAML(existing []byte, name string) ([]byte, bool, error) {
	var doc yaml.Node
	if len(bytes.TrimSpace(existing)) == 0 {
		return nil, false, nil
	}
	if err := yaml.Unmarshal(existing, &doc); err != nil {
		return nil, false, fmt.Errorf("existing config is not valid YAML: %w", err)
	}
	if out, ok := unmergeGooseText(existing, name); ok {
		return out, true, nil
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return nil, false, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, false, nil
	}
	ext := mappingValue(root, "extensions")
	if ext == nil || ext.Kind != yaml.MappingNode {
		return nil, false, nil
	}

	found := false
	var newContent []*yaml.Node
	for i := 0; i < len(ext.Content); i += 2 {
		k := ext.Content[i]
		v := ext.Content[i+1]
		if k.Value == name {
			found = true
			continue
		}
		newContent = append(newContent, k, v)
	}
	if !found {
		return nil, false, nil
	}
	ext.Content = newContent
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, false, fmt.Errorf("encode YAML: %w", err)
	}
	return buf.Bytes(), true, nil
}

// clientHook is where and for which tools a client's PreToolUse hook goes.
// Only a client with a hook shape (hookrouter.ShapeFor, by its short name) has
// one: the router answers in that shape.
type clientHook struct {
	Path    string
	Matcher string
}

// hookSupport is the one line `install --list` shows for a client's hooks.
func hookSupport(c mcpClient) string {
	switch {
	case c.Hook != nil:
		return "hooks: pre-tool on " + c.Hook.Matcher + " (" + c.Hook.Path + ")"
	case c.Name == "Claude Code":
		return "hooks: pre-tool, post-tool and session (graphlume init --claude)"
	case hookPayloadDiffers[c.Name]:
		return "hooks: none (the client has hooks, but a payload GraphLume does not read yet)"
	}
	return "hooks: none (client has no hook API)"
}

// hookPayloadDiffers names clients that have a hook mechanism whose input or
// output is not Claude Code's, or is not documented in full: not wired, so
// that a hook is never registered that cannot answer.
var hookPayloadDiffers = map[string]bool{"Cursor": true, "Gemini CLI": true, "Windsurf": true, "Windsurf Next": true}

// installClientHook adds the client's hook. It returns what was done, "" for
// a client with no hook or one already in place. Dry-run writes nothing.
func installClientHook(home, root string, c mcpClient, dryRun bool) (string, error) {
	if c.Hook == nil {
		return "", nil
	}
	var write func([]byte) error
	if !dryRun {
		write = func(b []byte) error {
			if err := os.MkdirAll(filepath.Dir(c.Hook.Path), 0o750); err != nil {
				return err
			}
			return writeFileAtomic(c.Hook.Path, b)
		}
	}
	before, after, err := claudeconfig.Apply(c.Hook.Path,
		func() ([]byte, error) { return os.ReadFile(c.Hook.Path) }, // #nosec G304 -- fixed client path
		claudeconfig.SetHookFor(c.Hook.Matcher), write)
	if err != nil {
		return "", fmt.Errorf("hook for %s: %w", c.Name, err)
	}
	if before != nil && string(before) == string(after) {
		return "", nil
	}
	if before == nil && !dryRun {
		recordCreatedConfig(home, root, c.Hook.Path)
	}
	if dryRun {
		return "would add the pre-tool hook (" + c.Hook.Matcher + ") to " + c.Hook.Path, nil
	}
	return "added the pre-tool hook (" + c.Hook.Matcher + ") to " + c.Hook.Path, nil
}

// unmergeContinueYAML reports whether the standalone Continue file is
// GraphLume's. The file is owned by GraphLume, so removing the server removes
// the file: the result is empty and the caller deletes it (see
// writeUnmerged).
func unmergeContinueYAML(existing []byte, name string) ([]byte, bool, error) {
	var doc struct {
		MCPServers []struct {
			Name string `yaml:"name"`
		} `yaml:"mcpServers"`
	}
	if err := yaml.Unmarshal(existing, &doc); err != nil {
		return nil, false, nil //nolint:nilerr // a file that does not parse holds no entry of ours; it is left as it is
	}
	for _, s := range doc.MCPServers {
		if s.Name == name {
			return nil, true, nil
		}
	}
	return nil, false, nil
}

// writeUnmerged stores the result of unmergeClientConfig: the file is
// rewritten, or deleted for a client whose file only holds GraphLume.
func writeUnmerged(home, root string, c mcpClient, unmerged []byte) error {
	// A config left with nothing in it once GraphLume's entry is out goes,
	// rather than staying behind as "{}", when install created it; the
	// user's own file is kept (createdconfigs.go, CLI end-to-end C2).
	if c.Format == fmtContinueYAML {
		return removeIfPresent(c.Path)
	}
	return removeEmptiedConfig(home, root, c.Path, unmerged)
}

// emptyConfigDocument reports a config with nothing in it: blank, or a JSON
// object with no members. A file holding comments only is not empty.
func emptyConfigDocument(b []byte) bool {
	t := bytes.TrimSpace(b)
	if len(t) == 0 {
		return true
	}
	if t[0] != '{' {
		return false
	}
	var m map[string]json.RawMessage
	return json.Unmarshal(t, &m) == nil && len(m) == 0
}

// removeIfPresent removes path; one already gone is not an error.
func removeIfPresent(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
