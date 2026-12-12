package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sutrakam/graphlume/internal/config"
)

// initPlan is what init would do with the flags it was given. It is built
// without touching the disk beyond reading, so init --dry-run can print it.
type initPlan struct {
	root         string
	force        bool
	index        bool
	agents       bool
	rules        bool
	agentsMD     bool
	hooks        bool
	claude       bool
	claudeFile   string // under .claude: settings.json, or settings.local.json with --personal
	hookMode     string
	indexers     bool
	semantic     bool
	profile      string
	localOnly    bool
	clients      []string
	auditLogPath string
}

// runInitDryRun prints every file init would write and every hook it would
// install, and writes nothing. Home and project are only read.
func runInitDryRun(out io.Writer, jsonOut bool, p initPlan) error {
	dir := filepath.Join(p.root, IndexDir)
	index := filepath.Join(dir, IndexFile)
	files := []map[string]string{}
	add := func(kind, path, action string) {
		files = append(files, map[string]string{"kind": kind, "path": path, "action": action})
	}

	indexAction := "create"
	if _, err := os.Stat(index); err == nil {
		indexAction = "reuse"
		if p.force {
			indexAction = "recreate"
		}
	}
	add("index", index, indexAction)
	add("index", filepath.Join(dir, ".gitignore"), "create if absent")

	if p.claude {
		file := p.claudeFile
		if file == "" {
			file = claudeSharedSettings
		}
		add("claude", filepath.Join(p.root, ".claude", file), "register the PreToolUse hook ("+p.hookMode+")")
		add("claude", filepath.Join(dir, "pipeline.toml"), "create if absent")
		for _, n := range []string{".gitignore", ".claudeignore"} {
			add("claude", filepath.Join(p.root, n), "ignore .graphlume/tee/")
		}
	}

	var agents []installResult
	if p.agents {
		if home, err := os.UserHomeDir(); err == nil {
			profile := string(config.DefaultProfile)
			if p.profile != "" && config.MCPProfile(p.profile).Valid() {
				profile = p.profile
			}
			spec := agentServerSpec{Name: agentMCPName, Command: "graphlume",
				Args: []string{"--project", p.root, "serve", "--profile", profile, "--audit-log", p.auditLogPath}}
			agents, _ = installClients(home, p.root, spec, false, true, p.localOnly, p.clients)
		}
	}

	var guidance strings.Builder
	if p.rules {
		_ = injectAgentGuidanceTo(&guidance, p.root, true, p.agentsMD)
	}

	var hooks []string
	hookNote := ""
	if p.hooks {
		switch {
		case !insideGitRepository(p.root):
			hookNote = "skipped: not a git repository"
		case hooksInWorkTree(p.root):
			hookNote = "skipped: hooks are in the work tree (run 'graphlume hooks install')"
		default:
			dirH, err := hooksDir(p.root)
			if err != nil {
				hookNote = "skipped: " + err.Error()
				break
			}
			for _, n := range managedHookNames {
				hooks = append(hooks, filepath.Join(dirH, n))
			}
		}
	}

	steps := []string{}
	if p.index {
		steps = append(steps, "index and resolve references")
	}
	if p.indexers {
		steps = append(steps, "guided compiler indexer setup (nothing is installed without a yes)")
	}
	if p.semantic {
		steps = append(steps, "turn on semantic search")
	}

	if jsonOut {
		return emitJSON(out, map[string]any{
			"dry_run": true, "written": false, "files": files, "agents": agents,
			"guidance": guidance.String(), "hooks": hooks, "hooks_note": hookNote, "steps": steps,
		})
	}
	_, _ = fmt.Fprintln(out, "Dry run: this is what init would do.")
	_, _ = fmt.Fprintln(out, "\nFiles:")
	for _, f := range files {
		_, _ = fmt.Fprintf(out, "  would %-10s %s\n", f["action"], f["path"])
	}
	if p.agents {
		_, _ = fmt.Fprintln(out, "\nCoding agents:")
		if printInstallResults(out, agents, true); len(agents) == 0 {
			_, _ = fmt.Fprintln(out, "  none detected on this machine")
		}
	}
	if p.rules {
		_, _ = fmt.Fprintln(out, "\nAgent guidance:")
		_, _ = fmt.Fprint(out, guidance.String())
	}
	if p.hooks {
		_, _ = fmt.Fprintln(out, "\nGit hooks:")
		for _, h := range hooks {
			_, _ = fmt.Fprintf(out, "  would install %s\n", h)
		}
		if hookNote != "" {
			_, _ = fmt.Fprintf(out, "  %s\n", hookNote)
		}
	}
	if len(steps) > 0 {
		_, _ = fmt.Fprintln(out, "\nSteps:")
		for _, s := range steps {
			_, _ = fmt.Fprintf(out, "  would %s\n", s)
		}
	}
	_, _ = fmt.Fprintln(out, "\nNothing was written. Run without --dry-run to apply.")
	return nil
}
