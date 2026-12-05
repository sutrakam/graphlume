package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/satyendrakumarsingh/graphlume/internal/claudeconfig"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/instrfile"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
)

func newCleanCmd(g *Global) *cobra.Command {
	var (
		all       bool
		agents    bool
		processes bool
		hooks     bool
		self      bool
		force     bool
		dryRun    bool
		explain   bool
	)

	cmd := &cobra.Command{
		Use:         "clean",
		Annotations: map[string]string{textOnlyOutput: "true"},
		Short:       "Clean GraphLume indexes, caches, processes, and agent configurations",
		Long: `Removes GraphLume artifacts, caches, background daemons, and agent integrations.

DEFAULT BEHAVIOR (no flags):
  Safely cleans the current repository:
  - Removes .graphlume/ databases, logs, and locks
  - Uninstalls git hooks (.git/hooks/post-commit, post-merge, post-checkout)
  - Strips injected guidance blocks from AGENTS.md, .cursorrules, CLAUDE.md, etc.
  - Unregisters the repository from ~/.graphlume/registry.json
  - Cleans local project-scoped MCP configs (.mcp.json, .cursor/mcp.json)

COMMAND SCOPES:
  --all, -a    Full machine purge: terminates running processes, unregisters
               from all coding agents, removes ~/.graphlume/, and cleans all
               registered projects across the system
  --agents     Unregister GraphLume MCP server from all detected coding agents
               (Cursor, Claude Desktop/Code, VS Code, Zed, Antigravity, Cline, Windsurf, etc.)
  --processes  Terminate all running graphlume background processes (serve, watch)
  --hooks      Uninstall git hooks from the current repository
  --self       Remove the graphlume executable binary itself from system PATH
  --dry-run    Preview every cleanup action without modifying files or killing processes
  --force, -f  Skip interactive confirmation prompt on full cleanup
  --explain    Display detailed architectural guide of all artifacts, files, and recovery steps

EXAMPLES:
  # Reset the current repository index and git hooks
  $ graphlume clean

  # Preview a full machine cleanup without making changes
  $ graphlume clean --all --dry-run

  # Unregister GraphLume from all AI coding agents without deleting indexes
  $ graphlume clean --agents

  # Terminate all running GraphLume background servers and watchers
  $ graphlume clean --processes

  # Completely eradicate GraphLume from your system including binary
  $ graphlume clean --all --self -f

  # Read in-depth architectural explanation of all GraphLume files
  $ graphlume clean --explain`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()

			if explain {
				printCleanExplanation(out)
				return nil
			}

			home, _ := os.UserHomeDir()
			root := g.Config().RepoRoot

			if all {
				agents = true
				processes = true
				hooks = true
			}

			isDefaultProjectClean := !all && !agents && !processes && !hooks && !self

			// A full cleanup with nobody at a terminal to confirm it (a script,
			// an agent's shell) must be asked for explicitly: skipping the
			// prompt silently would let `clean --all` purge everything unasked.
			if (all || self) && !force && !dryRun && !isInteractiveTerminal() {
				return errors.New("refusing a full cleanup without confirmation: no terminal to ask on. " +
					"Run it again with --force, or preview it with --dry-run")
			}
			// Interactive confirmation for destructive full cleanups when not forced
			if (all || self) && !force && !dryRun && isInteractiveTerminal() {
				target := "all registered projects, agent integrations, and global state"
				if self {
					target += ", AND remove the graphlume binary"
				}
				u := NewUI(out)
				u.Warn("You are about to perform a full GraphLume cleanup (%s).", target)
				u.Prompt("Are you sure you want to proceed?", false)
				scanner := bufio.NewScanner(os.Stdin)
				if scanner.Scan() {
					ans := strings.ToLower(strings.TrimSpace(scanner.Text()))
					if ans != "y" && ans != "yes" {
						_, _ = fmt.Fprintln(out, "Cleanup aborted.")
						return nil
					}
				} else {
					// No answer (end of input): finish the prompt's line.
					_, _ = fmt.Fprintln(out)
					_, _ = fmt.Fprintln(out, "Cleanup aborted.")
					return nil
				}
			}

			if dryRun {
				_, _ = fmt.Fprintln(out, warnTitle(out, "[DRY RUN]")+" Previewing cleanup actions:")
			}

			// 1. Terminate running background processes
			if processes || all {
				pids, err := killGraphlumeProcesses(dryRun)
				if err != nil {
					g.Log().Warn("kill processes", "error", err)
				}
				if len(pids) > 0 {
					verb := "Terminated"
					if dryRun {
						verb = "Would terminate"
					}
					_, _ = fmt.Fprintf(out, "%s %s %d running GraphLume process(es) (PIDs: %s)\n", headMark(out, dryRun), verb, len(pids), joinPIDs(pids))
				} else if processes {
					_, _ = fmt.Fprintln(out, infoMark(out)+" No running GraphLume processes found.")
				}
			} else if isDefaultProjectClean {
				if pids := stopProjectProcesses(root, dryRun); len(pids) > 0 {
					verb := "Stopped"
					if dryRun {
						verb = "Would stop"
					}
					_, _ = fmt.Fprintf(out, "%s %s %d running GraphLume process(es) for this project (PIDs: %s)\n", headMark(out, dryRun), verb, len(pids), joinPIDs(pids))
				}
			}

			// 2. Unregister from coding agents
			if agents || all {
				agentActions, err := cleanAgentConfigs(home, root, dryRun)
				if err != nil {
					g.Log().Warn("clean agents", "error", err)
				}
				if len(agentActions) > 0 {
					verb := "Unregistered"
					if dryRun {
						verb = "Would unregister"
					}
					_, _ = fmt.Fprintf(out, "%s %s from %d coding agent configuration(s):\n", headMark(out, dryRun), verb, len(agentActions))
					actionList(out, agentActions, dryRun)
				} else if agents {
					_, _ = fmt.Fprintln(out, infoMark(out)+" No coding agents were currently registered with GraphLume.")
				}
			}

			// 3. Clean current project (databases, git hooks, guidance blocks).
			// Only a real project: run from ~ or / the "project" would be the
			// home directory, whose .graphlume is the global state.
			if reason := projectCleanRefusal(root, home); reason != "" && (isDefaultProjectClean || hooks) && !all {
				return fmt.Errorf("not cleaning %s: %s", root, reason)
			} else if reason != "" && all {
				_, _ = fmt.Fprintf(out, infoMark(out)+" Skipping the current directory (%s): %s.\n", root, reason)
			} else if isDefaultProjectClean || all || hooks {
				projActions, err := cleanCurrentProject(root, home, hooks || all || isDefaultProjectClean, dryRun)
				if err != nil {
					return fmt.Errorf("clean project %s: %w", root, err)
				}
				if len(projActions) > 0 {
					verb := "Cleaned"
					if dryRun {
						verb = "Would clean"
					}
					_, _ = fmt.Fprintf(out, "%s %s project repository (%s):\n", headMark(out, dryRun), verb, root)
					actionList(out, projActions, dryRun)
				} else if isDefaultProjectClean {
					_, _ = fmt.Fprintf(out, infoMark(out)+" Project %s is already clean (no .graphlume/ or git hooks found).\n", root)
				}
			}

			// 4. If --all is requested, also clean all other projects tracked in the global registry
			if all && home != "" {
				if reg, err := multirepo.LoadGlobalRegistry(home); err == nil {
					for _, proj := range reg.Projects {
						if proj.RootPath != "" && multirepo.CanonicalPath(proj.RootPath) != multirepo.CanonicalPath(root) &&
							projectCleanRefusal(proj.RootPath, home) == "" {
							pActions, _ := cleanCurrentProject(proj.RootPath, "", hooks, dryRun)
							if len(pActions) > 0 {
								verb := "Cleaned"
								if dryRun {
									verb = "Would clean"
								}
								_, _ = fmt.Fprintf(out, "%s %s registered project (%s):\n", headMark(out, dryRun), verb, proj.RootPath)
								actionList(out, pActions, dryRun)
							}
						}
					}
				}
			}

			// 5. Remove global state (~/.graphlume)
			if all {
				globalActions, err := cleanGlobalState(home, dryRun)
				if err != nil {
					return fmt.Errorf("clean global state: %w", err)
				}
				if len(globalActions) > 0 {
					verb := "Removed"
					if dryRun {
						verb = "Would remove"
					}
					_, _ = fmt.Fprintf(out, "%s %s global control plane & cache:\n", headMark(out, dryRun), verb)
					actionList(out, globalActions, dryRun)
				}
			}

			// 6. Self-removal of the binary
			if self {
				binaryPath, err := cleanBinarySelf(dryRun)
				if err != nil {
					return fmt.Errorf("self-removal: %w", err)
				}
				verb := "Removed"
				if dryRun {
					verb = "Would remove"
				}
				_, _ = fmt.Fprintf(out, "%s %s GraphLume binary (%s)\n", successMark(out), verb, binaryPath)
			}

			if dryRun {
				_, _ = fmt.Fprintln(out, "\nDry run complete. No files or processes were modified.")
			} else {
				_, _ = fmt.Fprintln(out, "\nGraphLume cleanup complete.")
			}
			return nil
		},
	}

	cmd.Flags().BoolVarP(&all, "all", "a", false, "machine-wide cleanup: processes, agents, ~/.graphlume, and all registered projects")
	cmd.Flags().BoolVar(&agents, "agents", false, "unregister GraphLume MCP server from all detected coding agents")
	cmd.Flags().BoolVar(&processes, "processes", false, "terminate all running GraphLume background processes")
	cmd.Flags().BoolVar(&hooks, "hooks", false, "uninstall GraphLume git hooks from current repository")
	cmd.Flags().BoolVar(&self, "self", false, "remove the graphlume executable binary itself")
	cmd.Flags().BoolVarP(&force, "force", "f", false, "skip confirmation prompt on full cleanup")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show actions without making changes")
	cmd.Flags().BoolVar(&explain, "explain", false, "display in-depth architectural guide of all artifacts and recovery steps")

	return cmd
}

// isInteractiveTerminal reports whether stdin is a terminal a person can
// answer on. A character-device test also accepted /dev/null.
func isInteractiveTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd()))
}

func stopProjectProcesses(root string, dryRun bool) []int {
	if root == "" {
		return nil
	}
	entries, err := procreg.List()
	if err != nil {
		return nil
	}
	self := os.Getpid()
	var pids []int
	for _, e := range entries {
		if e.Project != root || e.PID <= 0 || e.PID == self {
			continue
		}
		pids = append(pids, e.PID)
		if dryRun {
			continue
		}
		if p, err := os.FindProcess(e.PID); err == nil {
			_ = p.Kill()
		}
	}
	if !dryRun && len(pids) > 0 {
		time.Sleep(100 * time.Millisecond)
	}
	return pids
}

func killGraphlumeProcesses(dryRun bool) ([]int, error) {
	// Exact executable name only. `pgrep -f graphlume` matched any command
	// line containing the word: an editor, a shell or `go test` running in a
	// checkout named graphlume, a `tail` of its log. Those must never be
	// signalled.
	selfPID := os.Getpid()
	out, pgrepErr := exec.Command("pgrep", "-x", "graphlume").Output()
	if pgrepErr != nil {
		return nil, nil //nolint:nilerr // no match, or no pgrep: nothing to stop
	}
	var stopped []int
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		pid, err := strconv.Atoi(strings.TrimSpace(line))
		if err != nil || pid == selfPID || pid <= 1 {
			continue
		}
		if !isGraphlumeExecutable(pid) {
			continue
		}
		if !dryRun {
			if err := stopProcess(pid); err != nil {
				continue // not ours to signal (another user's), or already gone
			}
		}
		stopped = append(stopped, pid)
	}
	return stopped, nil
}

// isGraphlumeExecutable re-checks a pid's executable name, since pgrep's
// name can be truncated and the pid may have been reused since it listed it.
func isGraphlumeExecutable(pid int) bool {
	comm, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
	if err != nil {
		return false
	}
	name := filepath.Base(strings.TrimSpace(string(comm)))
	return name == "graphlume" || name == "graphlume.exe"
}

// stopProcess sends SIGTERM, waits up to two seconds for the process to exit,
// then sends SIGKILL. It waits in this process: a timer would never fire,
// because the CLI exits as soon as clean returns.
func stopProcess(pid int) error {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return proc.Kill() // Windows has no SIGTERM for another process
	}
	if err := proc.Signal(syscall.SIGTERM); err != nil {
		return err
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if sigErr := proc.Signal(syscall.Signal(0)); sigErr != nil {
			return nil //nolint:nilerr // the process has exited, which is what was waited for
		}
		time.Sleep(100 * time.Millisecond)
	}
	if isGraphlumeExecutable(pid) { // still the same program, not a reused pid
		return proc.Kill()
	}
	return nil
}

func cleanAgentConfigs(home, root string, dryRun bool) ([]string, error) {
	var actions []string
	clients := mcpClients(home, root)
	for _, c := range clients {
		if _, err := os.Stat(c.Path); err != nil {
			continue
		}
		data, err := os.ReadFile(c.Path)
		if err != nil {
			continue
		}
		unmerged, removed, err := unmergeClientConfig(c, data, agentMCPName)
		if err != nil || !removed {
			continue
		}
		if !dryRun {
			if err := writeFileAtomic(c.Path, unmerged); err != nil {
				return actions, fmt.Errorf("write %s: %w", c.Path, err)
			}
		}
		actions = append(actions, fmt.Sprintf("%s (%s)", c.Name, c.Path))
	}
	actions = append(actions, cleanStatusLines(home, root, dryRun)...)
	return append(actions, cleanClaudeHooks(home, root, dryRun)...), nil
}

// cleanStatusLines takes GraphLume's status line out of Claude Code's
// settings, where it would otherwise run a command that is gone. A file that
// cannot be read or written is passed over, as a client's config is above.
func cleanStatusLines(home, root string, dryRun bool) []string {
	var actions []string
	for _, path := range claudeSettings(home, root) {
		data, err := claudeconfig.ReadFile(path)
		if err != nil {
			continue
		}
		s, ok, err := claudeconfig.Read(data)
		if err != nil || !ok || !s.Ours() {
			continue
		}
		if !dryRun {
			if changed, err := claudeconfig.Edit(path, claudeconfig.Remove); err != nil || !changed {
				continue
			}
		}
		actions = append(actions, fmt.Sprintf("Claude Code status line (%s)", path))
	}
	return actions
}

func cleanCurrentProject(root, home string, doHooks, dryRun bool) ([]string, error) {
	var actions []string
	// 1. Remove database and index directories
	for _, dir := range []string{IndexDir} {
		p := filepath.Join(root, dir)
		if _, err := os.Stat(p); err == nil {
			if !dryRun {
				if err := os.RemoveAll(p); err != nil {
					return actions, fmt.Errorf("remove %s: %w", p, err)
				}
			}
			actions = append(actions, fmt.Sprintf("Removed %s directory", dir))
		}
	}
	if dir, err := pipeline.CompilerCacheDir(root); err == nil {
		if _, err := os.Stat(dir); err == nil {
			if !dryRun {
				if err := os.RemoveAll(dir); err != nil {
					return actions, fmt.Errorf("remove %s: %w", dir, err)
				}
			}
			actions = append(actions, "Removed the compiler index cache "+dir)
		}
	}
	// 2. Remove git hooks. A dry run only looks: removing them here was the
	// one change a preview made.
	if doHooks {
		had := false
		if dryRun {
			had = hasManagedHooks(root)
		} else {
			had, _ = UninstallCommitHook(root)
		}
		if had {
			actions = append(actions, "Uninstalled git hooks (.git/hooks/)")
		}
	}
	// 3. Clean guidance blocks from AGENTS.md, CLAUDE.md, .cursorrules, etc.
	guidanceActions, _ := cleanProjectGuidance(root, dryRun)
	actions = append(actions, guidanceActions...)

	// 4. Unregister from global control plane registry
	if home != "" {
		if reg, err := multirepo.LoadGlobalRegistry(home); err == nil {
			if projectRegistered(reg, root) {
				if !dryRun {
					_ = multirepo.UnregisterProject(context.Background(), home, root)
				}
				actions = append(actions, "Removed the project from ~/.graphlume/registry.json")
			}
		}
	}
	// 5. Clean project-scoped MCP configs (.mcp.json, .cursor/mcp.json)
	clients := mcpClients(home, root)
	for _, c := range clients {
		if isProjectScoped(c, root) {
			if _, err := os.Stat(c.Path); err == nil {
				data, err := os.ReadFile(c.Path)
				if err == nil {
					unmerged, removed, err := unmergeClientConfig(c, data, agentMCPName)
					if err == nil && removed {
						if !dryRun {
							if err := writeFileAtomic(c.Path, unmerged); err != nil {
								return actions, fmt.Errorf("write %s: %w", c.Path, err)
							}
						}
						actions = append(actions, fmt.Sprintf("Removed MCP registration from %s", c.Path))
					}
				}
			}
		}
	}
	return actions, nil
}

// projectRegistered reports whether the global registry holds root itself.
func projectRegistered(reg *multirepo.GlobalRegistry, root string) bool {
	canon := multirepo.CanonicalPath(root)
	for _, p := range reg.Projects {
		if multirepo.CanonicalPath(p.RootPath) == canon {
			return true
		}
	}
	return false
}

// hasManagedHooks reports whether any hook GraphLume manages carries its
// block, without changing anything.
func hasManagedHooks(root string) bool {
	dir, err := hooksDir(root)
	if err != nil {
		return false
	}
	for _, name := range managedHookNames {
		data, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // the project's own hooks directory
		if err != nil {
			continue
		}
		if _, had := stripBlock(string(data)); had {
			return true
		}
	}
	return false
}

func stripDelimited(content, openTag, closeTag string) (string, bool) {
	start := strings.Index(content, openTag)
	if start < 0 {
		return content, false
	}
	end := strings.Index(content, closeTag)
	if end < 0 || end < start {
		return content, false
	}
	end += len(closeTag)
	if end < len(content) && content[end] == '\n' {
		end++
	}
	result := content[:start] + content[end:]
	return result, true
}

func cleanProjectGuidance(root string, dryRun bool) ([]string, error) {
	t, err := instrfile.OpenTree(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = t.Close() }()
	var actions []string
	for _, rel := range append([]string{guidanceCreate, "CONVENTIONS.md"}, guidanceUpdate...) {
		act, err := cleanOne(t, rel, dryRun)
		if err != nil {
			return actions, fmt.Errorf("clean %s: %w", rel, err)
		}
		if act != "" {
			actions = append(actions, act)
		}
	}
	return actions, nil
}

// cleanOne takes GraphLume's blocks out of one file, or removes the file when
// nothing else was in it. A refusal becomes a "Skipped" action.
func cleanOne(t *instrfile.Tree, rel string, dryRun bool) (string, error) {
	f, err := t.Read(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if r, ok := instrfile.IsRefusal(err); ok {
		if r.Reason == instrfile.ReasonDirectory {
			return "", nil
		}
		return skipAction(r), nil
	}
	if err != nil {
		return "", err
	}
	cleaned, removed, created := stripGuidance(f.Data)
	if !removed {
		return "", nil
	}
	var werr error
	switch {
	case dryRun:
		werr = t.Writable(f)
	case created:
		werr = t.Remove(f)
	default:
		werr = t.Write(f, cleaned)
	}
	if r, ok := instrfile.IsRefusal(werr); ok {
		return skipAction(r), nil
	}
	if werr != nil {
		return "", werr
	}
	if created {
		return fmt.Sprintf("Removed %s (contained only GraphLume guidance)", rel), nil
	}
	return fmt.Sprintf("Removed GraphLume guidance block from %s", rel), nil
}

func skipAction(r *instrfile.Refusal) string {
	return fmt.Sprintf("Skipped %s (%s): %s", r.Rel, r.Reason, r.Advice())
}

// stripGuidance removes both GraphLume blocks. created says only GraphLume's
// text was in the file, so the file itself can go.
func stripGuidance(content []byte) (out []byte, removed, created bool) {
	s, hadAgent := stripDelimited(string(content), agentGuidanceOpen, agentGuidanceClose)
	s, hadCLI := stripDelimited(s, cliGuidanceOpen, cliGuidanceClose)
	removed = hadAgent || hadCLI
	return []byte(s), removed, removed && strings.TrimSpace(s) == ""
}

func cleanGlobalState(home string, dryRun bool) ([]string, error) {
	var actions []string
	for _, dir := range []string{multirepo.GlobalRegistryDir} {
		p := filepath.Join(home, dir)
		if _, err := os.Stat(p); err == nil {
			if !dryRun {
				if err := os.RemoveAll(p); err != nil {
					return actions, fmt.Errorf("remove %s: %w", p, err)
				}
			}
			actions = append(actions, fmt.Sprintf("Removed ~/%s", dir))
		}
	}
	if dir, err := pipeline.CompilerCacheBase(); err == nil {
		if _, err := os.Stat(dir); err == nil {
			if !dryRun {
				if err := os.RemoveAll(dir); err != nil {
					return actions, fmt.Errorf("remove %s: %w", dir, err)
				}
			}
			actions = append(actions, "Removed every compiler index cache "+dir)
		}
	}
	if uc, err := config.UserConfigPath(); err == nil {
		if _, err := os.Stat(uc); err == nil {
			if !dryRun {
				_, _ = config.ForgetDeclined(uc)
				_ = config.ClearSemanticConsent(uc)
			}
			actions = append(actions, "Reset remembered declined toolchains and semantic search consent in user config")
		}
	}
	return actions, nil
}

func cleanBinarySelf(dryRun bool) (string, error) {
	execPath, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("resolve executable: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(execPath)
	if err == nil {
		execPath = resolved
	}
	if pm := packageManagerOf(execPath); pm != "" {
		return execPath, fmt.Errorf("%s was installed by %s; remove it with %s so the package manager's records stay consistent",
			execPath, pm, packageManagerUninstall[pm])
	}
	if !dryRun {
		if err := os.Remove(execPath); err != nil {
			return execPath, fmt.Errorf("remove binary %s: %w", execPath, err)
		}
	}
	return execPath, nil
}

func printCleanExplanation(w io.Writer) {
	_, _ = fmt.Fprintln(w, `================================================================================
               GRAPHLUME CLEANUP & UNINSTALLATION MANUAL
================================================================================

OVERVIEW
  GraphLume is designed to be completely cleanable from any system without
  leaving orphaned processes, locks, or corrupted tool configurations behind.
  All state is strictly partitioned into predictable locations:

1. BACKGROUND PROCESSES & DAEMONS
   - On-demand MCP servers spawned by coding agents (e.g. 'graphlume serve')
   - Live filesystem watchers (e.g. 'graphlume watch')
   Action: Terminated with SIGTERM and fallback kill.
   Target Flag: --processes (or included in --all)

2. PROJECT CODEBASE ARTIFACTS
   - Directory: <project-root>/.graphlume/
     Contains 'index.db' (SQLite AST & symbol graph), 'workspace.db' (federated
     contracts), 'reindex.lock' (write lock), and 'audit.jsonl' (query logs,
     with its rotated 'audit-*.jsonl' files and 'audit.lock').
   - Git Hooks: .git/hooks/post-commit, post-merge, post-checkout
     Managed hook blocks tagged '# >>> graphlume post-commit >>>'.
   - Agent Guidance: AGENTS.md, CLAUDE.md, .cursorrules, .windsurfrules, etc.
     Injected guidance blocks tagged '<!-- graphlume:guidance -->'. If the file
     contained only GraphLume guidance, it is deleted cleanly; otherwise, other
     content is preserved byte-for-byte.
   - Project MCP Configs: .mcp.json, .cursor/mcp.json
   Target: Cleaned by default in current project (or all projects with --all).

3. GLOBAL MACHINE STATE & CACHE
   - Directory: ~/.graphlume/
     Contains 'registry.json' (global project catalog) and 'registry.lock'.
   Target Flag: --all

4. CODING AGENT MCP CONFIGURATIONS
   - Unregisters the "graphlume" entry across all 30+ supported AI tools:
     Cursor, Claude Desktop, Claude Code, VS Code, Zed, Antigravity,
     Cline, Windsurf, Roo, Continue, Junie, mcphub.nvim, and more.
   - Preserves all other MCP servers, tokens, and settings completely untouched.
   Target Flag: --agents (or included in --all)

5. EXECUTABLE BINARY (SELF-REMOVAL)
   - Removes the 'graphlume' binary from wherever it was installed in PATH
     (e.g., ~/.local/bin/graphlume or $(go env GOPATH)/bin/graphlume).
   Target Flag: --self

HOW TO RECOVER
  If you clean a repository or machine and wish to re-enable GraphLume later:
  1. Re-install binary: go install github.com/satyendrakumarsingh/graphlume/cmd/graphlume@latest
  2. In your project: graphlume init --all
================================================================================`)
}

// projectCleanRefusal says why root is not a project clean may remove things
// from, or "" when it is. The home directory, the filesystem root and their
// ancestors are never projects: ~/.graphlume is the global state, and the
// agent configs under ~ are global ones.
func projectCleanRefusal(root, home string) string {
	if strings.TrimSpace(root) == "" {
		return "no project directory"
	}
	r := multirepo.CanonicalPath(root)
	if r == string(filepath.Separator) || filepath.Dir(r) == r {
		return "it is the filesystem root"
	}
	if home != "" {
		h := multirepo.CanonicalPath(home)
		if r == h {
			return "it is your home directory, whose .graphlume is GraphLume's global state; use --all for a full cleanup"
		}
		if strings.HasPrefix(h, r+string(filepath.Separator)) {
			return "it contains your home directory"
		}
	}
	for _, marker := range []string{IndexDir, ".git"} {
		if _, err := os.Stat(filepath.Join(r, marker)); err == nil {
			return ""
		}
	}
	return "it has no .graphlume/ and is not a git repository, so there is nothing of a project to clean"
}

// writeFileAtomic replaces path's content via a temporary file and a rename
// in the same directory, keeping path's mode. Agent configs are rewritten by
// their own editors too (Claude Code writes ~/.claude.json while it runs); a
// truncate-and-write could leave either side reading half a file.
func writeFileAtomic(path string, data []byte) error {
	target := path
	if lfi, err := os.Lstat(path); err == nil && lfi.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return fmt.Errorf("resolve symlink %s: %w", path, err)
		}
		target = resolved
	}
	mode := os.FileMode(0o600)
	if fi, err := os.Stat(target); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".graphlume-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, target)
}

// packageManagerOf names the package manager that owns an installed binary,
// from where it lives, or "" for a direct install.
func packageManagerOf(path string) string {
	p := filepath.ToSlash(path)
	switch {
	case strings.Contains(p, "/Cellar/") || strings.Contains(p, "/homebrew/") || strings.Contains(p, "/linuxbrew/"):
		return "Homebrew"
	case strings.Contains(strings.ToLower(p), "/scoop/apps/"):
		return "Scoop"
	case strings.Contains(strings.ToLower(p), "/winget/packages/"):
		return "WinGet"
	}
	return ""
}

var packageManagerUninstall = map[string]string{
	"Homebrew": "'brew uninstall graphlume'",
	"Scoop":    "'scoop uninstall graphlume'",
	"WinGet":   "'winget uninstall graphlume'",
}

// joinPIDs lists process ids as "12, 34" rather than Go's "[12 34]".
func joinPIDs(pids []int) string {
	parts := make([]string, len(pids))
	for i, p := range pids {
		parts[i] = strconv.Itoa(p)
	}
	return strings.Join(parts, ", ")
}

// actionText words a cleanup action for the report. The actions are recorded
// as done ("Removed ..."); under --dry-run nothing was, so the line says what
// would be done ("Remove ...") beneath its "Would ..." heading.
func actionText(act string, dryRun bool) string {
	if !dryRun {
		return act
	}
	for _, v := range [][2]string{{"Removed ", "Remove "}, {"Uninstalled ", "Uninstall "}} {
		if strings.HasPrefix(act, v[0]) {
			return v[1] + strings.TrimPrefix(act, v[0])
		}
	}
	return act
}

// headMark starts a cleanup heading: ✔ for what was done, the info mark for
// what a dry run would do, which has not happened.
func headMark(out io.Writer, dryRun bool) string {
	if dryRun {
		return infoMark(out)
	}
	return successMark(out)
}

// actionList prints a heading's actions: tree connectors at a terminal, as
// every other command lists children, and the plain "- " lines elsewhere.
func actionList(out io.Writer, acts []string, dryRun bool) {
	color := colorSupported(out)
	for i, act := range acts {
		if !color {
			_, _ = fmt.Fprintf(out, "    - %s\n", actionText(act, dryRun))
			continue
		}
		_, _ = fmt.Fprintf(out, "    %s%s%s%s\n", ansiGray, treeConnector(i, len(acts)), ansiReset, actionText(act, dryRun))
	}
}
