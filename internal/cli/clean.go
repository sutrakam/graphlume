package cli

import (
	"bufio"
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

	"github.com/sutrakam/graphlume/internal/binname"
	"github.com/sutrakam/graphlume/internal/claudeconfig"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/instrfile"
	"github.com/sutrakam/graphlume/internal/multirepo"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/procreg"
	"github.com/sutrakam/graphlume/internal/safefile"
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

		projectSpecs []string
		allProjects  bool
		only, keep   string
		list         bool
	)

	cmd := &cobra.Command{
		Use:   "clean",
		Short: "Clean GraphLume indexes, caches, processes, and agent configurations",
		Long: `Removes GraphLume artifacts, caches, background daemons, and agent integrations.

WHERE (pick one; the default is the current project):
  (none)           The current project.
  --target X       The registered project X (id, name or directory); repeatable.
                   Run it from anywhere.
  --all-projects   Every registered project, and nothing machine-wide.
  --everything, -a Every project, plus processes, agent registrations and
                   ~/.graphlume. (--all is a deprecated alias.)

WHAT (for any of the above; the default is every part):
  --only a,b       Clean only these parts.
  --keep a,b       Clean every part except these.
  The parts, in the order they are applied:
    processes  the project's own watch and serve processes
    claude     GraphLume's hook and status line in the project's .claude/settings*.json
               (your own hooks stay)
    hooks      git hooks
    guidance   blocks in CLAUDE.md, AGENTS.md, .cursorrules, ...
    ignore     the log directory's line in .gitignore and .claudeignore
    mcp        project-level MCP configs (.mcp.json, .cursor/mcp.json)
    index      .graphlume/ (databases, logs, locks)
    cache      the compiler index cache
    registry   the project's entry in ~/.graphlume/registry.json

MACHINE-WIDE (never part of a project cleanup):
  --agents     Unregister GraphLume from every coding agent (Cursor, Claude
               Desktop/Code, VS Code, Zed, Antigravity, Cline, Windsurf, ...).
               This is shared by every project, so removing it for one breaks
               the others until they are set up again.
  --processes  Terminate every running graphlume background process
  --self       Remove the graphlume executable itself from the system PATH

OTHER:
  --list       The registered projects and what GraphLume holds in each
  --hooks      The current project's git hooks only (same as --only hooks)
  --dry-run    Preview every action without changing anything
  --yes, -y    Skip the confirmation that more than one project, --everything
               and --self ask for, and the one a project clean asks for when
               its index holds invariants or lessons
  --explain    A guide to every artifact, file and recovery step

EXAMPLES:
  # Everything GraphLume put in the current project
  $ graphlume clean

  # See what is registered, and what each project holds
  $ graphlume clean --list

  # Detach two projects from Claude and git, keeping their indexes
  $ graphlume clean --target api --target web --keep index,cache,registry

  # Delete every index and leave every setting alone
  $ graphlume clean --all-projects --only index,cache

  # Preview a full machine cleanup without making changes
  $ graphlume clean --everything --dry-run

  # Unregister GraphLume from all AI coding agents without deleting indexes
  $ graphlume clean --agents

  # Terminate all running GraphLume background servers and watchers
  $ graphlume clean --processes

  # Completely eradicate GraphLume from your system including binary
  $ graphlume clean --everything --self -y

  # Read in-depth architectural explanation of all GraphLume files
  $ graphlume clean --explain`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()

			// --json answers a preview (--list, --dry-run) as one document; a
			// cleanup that changes things prints text and refuses it.
			asJSON := g.JSON || jsonFlag(cmd)
			if asJSON && !list && !dryRun {
				return fmt.Errorf("%w: '%s' prints text only and has no --json output unless it is a preview (--list or --dry-run); run it without --json", errInvalidArgument, cmd.CommandPath())
			}
			if asJSON && explain {
				return fmt.Errorf("%w: '%s --explain' prints text only and has no --json output; run it without --json", errInvalidArgument, cmd.CommandPath())
			}
			if explain {
				printCleanExplanation(out)
				return nil
			}

			home, _ := os.UserHomeDir()
			// An old `clean --project NAME` (see the root's pre-run) is read as
			// --target for one release.
			if g.cleanLegacyProject != "" && len(projectSpecs) == 0 {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Flag --project %q is not a directory; reading it as a registered project. Use --target to name one; this fallback ends next release.\n", g.cleanLegacyProject)
				projectSpecs = []string{g.cleanLegacyProject}
			}
			root := g.Config().RepoRoot

			if list {
				if asJSON {
					return printCleanListJSON(out, home)
				}
				return printCleanList(out, home)
			}

			// Under --json the text below is not printed; the dry run's
			// findings are gathered into one document instead.
			textOut := out
			var doc *cleanPreview
			if asJSON {
				out = io.Discard
				doc = &cleanPreview{DryRun: true, Processes: []int{}, Agents: []string{}, Projects: []projectResult{}, Global: []string{}}
			}

			parts, err := resolveParts(only, keep)
			if err != nil {
				return err
			}
			partsGiven := only != "" || keep != ""
			if all {
				agents = true
				processes = true
				hooks = true
			}
			// --hooks on its own is what it always was: the git hooks of this
			// project, and nothing else.
			if hooks && !all && !partsGiven {
				parts = partSet{partHooks: true}
			}

			scoped := len(projectSpecs) > 0 || allProjects
			machine := all || agents || processes || self
			// A binary a package manager owns is not ours to delete: skip it
			// before anything is confirmed or removed, and say who removes it.
			var selfPM string
			if self {
				if exe, err := selfExecutable(); err == nil {
					if pm := packageManagerOf(exe); pm != "" {
						selfPM = pm
						self = false
					}
				}
			}
			isDefaultProjectClean := !machine && !scoped
			cleanThis := isDefaultProjectClean || all || hooks || (partsGiven && !scoped)

			// The projects this run covers.
			var targets []cleanTarget
			switch {
			case len(projectSpecs) > 0:
				ts, err := resolveTargets(home, projectSpecs)
				if err != nil {
					return fmt.Errorf("--target: %w", err)
				}
				targets = ts
			case allProjects || all:
				ts, err := registryTargets(home)
				if err != nil {
					return fmt.Errorf("read the project registry: %w", err)
				}
				targets = ts
			}
			if allProjects && len(projectSpecs) > 0 {
				more, err := registryTargets(home)
				if err != nil {
					return fmt.Errorf("read the project registry: %w", err)
				}
				targets = mergeTargets(targets, more)
			}
			if cleanThis && !scoped {
				if reason := projectCleanRefusal(root, home); reason != "" {
					if !all {
						return fmt.Errorf("not cleaning %s: %s", root, reason)
					}
					_, _ = fmt.Fprintf(out, infoMark(out)+" Skipping the current directory (%s): %s.\n", root, reason)
				} else {
					targets = mergeTargets([]cleanTarget{targetFor("", "", root)}, targets)
				}
			}

			// Anything beyond one project, and every full cleanup, is confirmed;
			// with nobody at a terminal to ask it must be asked for explicitly.
			broad := all || self || len(targets) > 1
			if broad && !force && !dryRun && !isInteractiveTerminal() {
				return errors.New("refusing a cleanup of this size without confirmation: no terminal to ask on. " +
					"Run it again with --yes, or preview it with --dry-run")
			}
			if broad && !force && !dryRun && isInteractiveTerminal() {
				what := fmt.Sprintf("%d project(s) (%s)", len(targets), strings.Join(parts.names(), ", "))
				if all {
					what += ", the login service, agent integrations and global state"
				}
				if self {
					what += ", AND remove the graphlume binary"
				}
				u := NewUI(out)
				u.Warn("You are about to clean %s.", what)
				for _, t := range targets {
					_, _ = fmt.Fprintf(out, "    %s\n", t.Root)
				}
				u.Prompt("Are you sure you want to proceed?", false)
				scanner := bufio.NewScanner(cmd.InOrStdin())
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

			// A project clean that takes the index takes what people wrote
			// into it (invariants, lessons), which no rebuild brings back.
			if !broad && !force && !dryRun && parts[partIndex] {
				ok, err := confirmHumanDataLoss(out, cmd.InOrStdin(), targets, isInteractiveTerminal())
				if err != nil {
					return fmt.Errorf("not cleaning: %w", err)
				}
				if !ok {
					return nil
				}
			}

			if dryRun {
				_, _ = fmt.Fprintln(out, warnTitle(out, "[DRY RUN]")+" Previewing cleanup actions:")
			}
			if len(targets) > 0 && (len(targets) > 1 || partsGiven) {
				_, _ = fmt.Fprintf(out, "%s Cleaning %d project(s); parts: %s\n", infoMark(out), len(targets), strings.Join(parts.names(), ", "))
			}

			// stepFailures are the machine-wide steps that failed. They count
			// toward the exit status as a project that could not be cleaned
			// does: a warning alone let `clean` exit 0 with processes still
			// running or agents still registered.
			var stepFailures []string

			// 1. Remove the login service, before the processes: it starts
			// 'watch --all' again when that is stopped.
			if all {
				where, err := removeLoginService(dryRun)
				switch {
				case err != nil:
					g.Log().Warn("remove the login service", "error", err)
					stepFailures = append(stepFailures, "remove the login service: "+err.Error())
				case where != "":
					verb := "Removed"
					if dryRun {
						verb = "Would remove"
					}
					_, _ = fmt.Fprintf(out, "%s %s the login service that runs 'watch --all' (%s)\n", headMark(out, dryRun), verb, where)
				}
				if doc != nil {
					doc.LoginService = where
				}
			}

			// 2. Terminate this user's running GraphLume processes.
			if processes || all {
				pids, registryOnly, err := killGraphlumeProcesses(dryRun)
				if err != nil {
					g.Log().Warn("kill processes", "error", err)
					stepFailures = append(stepFailures, "stop processes: "+err.Error())
				}
				if doc != nil {
					doc.Processes = append(doc.Processes, pids...)
				}
				if len(pids) > 0 {
					verb := "Terminated"
					if dryRun {
						verb = "Would terminate"
					}
					_, _ = fmt.Fprintf(out, "%s %s %d running GraphLume process(es) (PIDs: %s)\n", headMark(out, dryRun), verb, len(pids), joinPIDs(pids))
				} else if processes && !registryOnly {
					_, _ = fmt.Fprintln(out, infoMark(out)+" No running GraphLume processes found.")
				}
				// Without pgrep only the registered long-running processes
				// (serve, watch, ui, enrich, auto-index) can be found, so
				// "none found" would be a claim this run cannot make.
				if registryOnly {
					_, _ = fmt.Fprintln(out, warnTitle(out, "[WARN]")+" Only registered GraphLume processes (serve, watch, ui, enrich, auto-index) can be found on this system; stop any other running graphlume command yourself before removing its files.")
				}
			}

			// 3. Unregister from coding agents, machine-wide.
			if agents || all {
				agentActions, err := cleanAgentConfigs(home, root, dryRun)
				if err != nil {
					g.Log().Warn("clean agents", "error", err)
					stepFailures = append(stepFailures, "unregister agents: "+err.Error())
				}
				if doc != nil {
					doc.Agents = append(doc.Agents, agentActions...)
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

			// 4. The projects: every one by the same part functions.
			failed := 0
			for _, t := range targets {
				res := runProject(t, home, parts, dryRun)
				if doc != nil {
					if res.Err != nil {
						res.Error = res.Err.Error()
					}
					if res.Actions == nil {
						res.Actions = []cleanAction{}
					}
					doc.Projects = append(doc.Projects, res)
				}
				switch {
				case res.Skipped != "":
					_, _ = fmt.Fprintf(out, infoMark(out)+" Skipping %s: %s.\n", t.Root, res.Skipped)
					continue
				case len(res.Actions) > 0:
					verb, what := "Cleaned", "project repository"
					if dryRun {
						verb = "Would clean"
					}
					if t.Missing {
						what = "project (its directory is gone)"
					}
					_, _ = fmt.Fprintf(out, "%s %s %s (%s):\n", headMark(out, dryRun), verb, what, t.Root)
					actionList(out, res.texts(), dryRun)
				case isDefaultProjectClean || len(targets) == 1:
					_, _ = fmt.Fprintf(out, infoMark(out)+" Project %s is already clean for %s.\n", t.Root, strings.Join(parts.names(), ", "))
				}
				if res.Err != nil {
					failed++
					_, _ = fmt.Fprintf(out, "%s %s was not cleaned completely: %v\n", warnTitle(out, "!"), t.Root, res.Err)
				}
			}

			// 5. Remove global state (~/.graphlume), after the registry was used.
			if all {
				globalActions, err := cleanGlobalState(home, dryRun)
				if err != nil {
					return fmt.Errorf("clean global state: %w", err)
				}
				if doc != nil {
					doc.Global = append(doc.Global, globalActions...)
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

			// 6. Self-removal of the binary.
			if self {
				binaryPath, shortPaths, err := cleanBinarySelf(dryRun)
				if err != nil {
					return fmt.Errorf("self-removal: %w", err)
				}
				if doc != nil {
					doc.Binary = binaryPath
					doc.ShortName = shortPaths
				}
				verb := "Removed"
				if dryRun {
					verb = "Would remove"
				}
				_, _ = fmt.Fprintf(out, "%s %s GraphLume binary (%s)\n", successMark(out), verb, binaryPath)
				for _, p := range shortPaths {
					_, _ = fmt.Fprintf(out, "%s %s gl, the short name (%s)\n", successMark(out), verb, p)
				}
			}

			if selfPM != "" {
				_, _ = fmt.Fprintf(out, "%s The GraphLume binary was installed by %s and was left in place; remove it with %s.\n",
					infoMark(out), selfPM, packageManagerUninstall[selfPM])
			}

			if doc != nil {
				doc.PackageManager = selfPM
				doc.Failed = failed
				doc.StepFailures = stepFailures
				if err := emitJSON(textOut, doc); err != nil {
					return err
				}
			}
			if dryRun {
				_, _ = fmt.Fprintln(out, "\nDry run complete. No files or processes were modified.")
			} else {
				_, _ = fmt.Fprintln(out, "\nGraphLume cleanup complete.")
			}
			switch {
			case failed > 0 && len(stepFailures) > 0:
				return fmt.Errorf("%d project(s) could not be cleaned completely; %s", failed, strings.Join(stepFailures, "; "))
			case failed > 0:
				return fmt.Errorf("%d project(s) could not be cleaned completely", failed)
			case len(stepFailures) > 0:
				return fmt.Errorf("cleanup did not finish: %s", strings.Join(stepFailures, "; "))
			}
			return nil
		},
	}

	cmd.Flags().BoolVarP(&all, "everything", "a", false, "machine-wide cleanup: processes, agents, ~/.graphlume, and all registered projects")
	// --all was the first name of --everything; it is an alias for one release.
	cmd.Flags().BoolVar(&all, "all", false, "deprecated alias for --everything")
	_ = cmd.Flags().MarkDeprecated("all", "use --everything")
	cmd.Flags().StringArrayVar(&projectSpecs, "target", nil, "clean this registered project (id, name or directory) instead of the current one; repeatable")
	cmd.Flags().BoolVar(&allProjects, "all-projects", false, "clean every registered project, and nothing machine-wide")
	cmd.Flags().StringVar(&only, "only", "", "clean only these parts, comma-separated: "+partNames())
	cmd.Flags().StringVar(&keep, "keep", "", "clean every part except these, comma-separated")
	cmd.Flags().BoolVar(&list, "list", false, "list the registered projects and what GraphLume has in each")
	cmd.Flags().BoolVar(&agents, "agents", false, "unregister GraphLume MCP server from all detected coding agents")
	cmd.Flags().BoolVar(&processes, "processes", false, "terminate your running GraphLume processes (not other users')")
	cmd.Flags().BoolVar(&hooks, "hooks", false, "uninstall GraphLume git hooks from current repository")
	cmd.Flags().BoolVar(&self, "self", false, "remove the graphlume executable binary itself")
	cmd.Flags().BoolVarP(&force, "yes", "y", false, "do not ask: skip the confirmation for a full cleanup and for a project whose index holds invariants or lessons")
	// --force used to mean "no prompt" here; it is now an alias for one release.
	cmd.Flags().BoolVarP(&force, "force", "f", false, "deprecated alias for --yes")
	_ = cmd.Flags().MarkDeprecated("force", "use --yes (-y)")
	_ = cmd.Flags().MarkShorthandDeprecated("force", "use -y")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show actions without making changes")
	cmd.Flags().BoolVar(&explain, "explain", false, "display in-depth architectural guide of all artifacts and recovery steps")

	return cmd
}

// isInteractiveTerminal reports whether stdin is a terminal a person can
// answer on. A character-device test also accepted /dev/null.
func isInteractiveTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd()))
}

// projectProcesses lists the running GraphLume processes for
// stopProjectProcesses; a test replaces it.
var projectProcesses = procreg.List

func stopProjectProcesses(root string, dryRun bool) []int {
	if root == "" {
		return nil
	}
	entries, err := projectProcesses()
	if err != nil {
		return nil
	}
	// A process records the root it was started in, which may be spelled
	// through a symlink (/tmp for /private/tmp); compare canonical paths.
	want := multirepo.CanonicalPath(root)
	self := os.Getpid()
	var pids []int
	for _, e := range entries {
		if e.Project == "" || multirepo.CanonicalPath(e.Project) != want || e.PID <= 0 || e.PID == self {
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

// pgrepUsable reports whether processes can be listed with pgrep: not on
// Windows, where there is none and os.Getuid is -1, nor where it is not
// installed. A test replaces it.
var pgrepUsable = func() bool {
	if runtime.GOOS == "windows" {
		return false
	}
	_, err := exec.LookPath("pgrep")
	return err == nil
}

// killGraphlumeProcesses stops this user's running GraphLume processes and
// returns their pids. registryOnly is true when pgrep could not be used and
// only the processes in the process registry were looked at: then an empty
// list does not mean nothing is running.
func killGraphlumeProcesses(dryRun bool) (pids []int, registryOnly bool, err error) {
	if !pgrepUsable() {
		if entries, snapErr := scanProcessSnapshot(); snapErr == nil {
			var stopped []int
			// gl.exe is GraphLume's only beside the marker install.ps1 -ShortName writes.
			withCopy := false
			if self, err := selfExecutable(); err == nil {
				withCopy = hasShortCopy(filepath.Dir(self))
			}
			for _, pid := range graphlumeSnapshotPIDs(entries, os.Getpid(), withCopy) {
				if !dryRun {
					if err := stopProcess(pid); err != nil {
						continue // already gone
					}
				}
				stopped = append(stopped, pid)
			}
			return stopped, false, nil
		}
		pids, err := stopRegisteredProcesses(dryRun)
		return pids, true, err
	}
	// Exact executable name only. `pgrep -f graphlume` matched any command
	// line containing the word: an editor, a shell or `go test` running in a
	// checkout named graphlume, a `tail` of its log. Those must never be
	// signalled.
	selfPID := os.Getpid()
	// pgrep exits 1 when nothing matches; either name may match nothing.
	out, _ := exec.Command("pgrep", pgrepGraphlumeArgs()...).Output()   //nolint:gosec // G204: fixed arguments and this process's own uid
	short, _ := exec.Command("pgrep", pgrepShortNameArgs()...).Output() //nolint:gosec // G204: fixed arguments and this process's own uid
	var stopped []int
	for _, line := range strings.Split(strings.TrimSpace(string(out)+"\n"+string(short)), "\n") {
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
	return stopped, false, nil
}

// stopRegisteredProcesses stops every process in the process registry, of
// any project. The registry holds only this user's entries, and listing it
// drops any whose pid is no longer the GraphLume command it names, so a
// reused pid is not signalled.
func stopRegisteredProcesses(dryRun bool) ([]int, error) {
	entries, err := projectProcesses()
	if err != nil {
		return nil, err
	}
	self := os.Getpid()
	var stopped []int
	for _, e := range entries {
		if e.PID <= 1 || e.PID == self {
			continue
		}
		if !dryRun {
			if err := stopProcess(e.PID); err != nil {
				continue // already gone
			}
		}
		stopped = append(stopped, e.PID)
	}
	return stopped, nil
}

// pgrepGraphlumeArgs lists processes named exactly graphlume that belong to
// the user running this command. What clean and uninstall remove is that
// user's ~/.graphlume, so another user's GraphLume is none of theirs; run
// with sudo, an unrestricted list would signal every user's.
func pgrepGraphlumeArgs() []string {
	return []string{"-u", strconv.Itoa(os.Getuid()), "-x", "graphlume"}
}

// isGraphlumeExecutable re-checks a pid's executable name, since pgrep's
// name can be truncated and the pid may have been reused since it listed it.
func isGraphlumeExecutable(pid int) bool {
	comm, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
	if err != nil {
		return false
	}
	name := filepath.Base(strings.TrimSpace(string(comm)))
	if name == "graphlume" || name == "graphlume.exe" {
		return true
	}
	if name != binname.Short {
		return false
	}
	self, err := selfExecutable()
	return err == nil && isOurShortNameProcess(pid, canonicalExecutable(self))
}

// pgrepShortNameArgs lists this user's processes named exactly gl: GraphLume
// started by its short name, or any other program called gl, which
// isOurShortNameProcess tells apart.
func pgrepShortNameArgs() []string {
	return []string{"-u", strconv.Itoa(os.Getuid()), "-x", binname.Short}
}

// isOurShortNameProcess reports whether pid, a process named gl, runs the
// same file as self. A gl that is another program is never signalled.
func isOurShortNameProcess(pid int, self string) bool {
	exe := processExecutable(pid)
	return exe != "" && sameExecutable(exe, self)
}

// processExecutable is the path of the file pid runs: /proc/<pid>/exe on
// Linux, else ps's command path when it is absolute (macOS, the BSDs); ""
// when neither says.
func processExecutable(pid int) string {
	if runtime.GOOS == "linux" {
		if p, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "exe")); err == nil {
			return p
		}
	}
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
	if err != nil {
		return ""
	}
	if p := strings.TrimSpace(string(out)); filepath.IsAbs(p) {
		return p
	}
	return ""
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
		var removed bool
		var writeErr error
		var write func([]byte) error
		if !dryRun {
			write = func(unmerged []byte) error {
				if err := writeUnmerged(home, root, c, unmerged); err != nil {
					writeErr = fmt.Errorf("write %s: %w", c.Path, err)
					return writeErr
				}
				return nil
			}
		}
		_, _, err := claudeconfig.Apply(c.Path,
			func() ([]byte, error) { return readClientConfig(c, root) },
			func(data []byte) ([]byte, error) {
				out, did, err := unmergeClientConfig(c, data, agentMCPName)
				removed = did
				if err != nil || !did {
					return data, err // nothing to take out: nothing to write
				}
				return out, nil
			}, write)
		if writeErr != nil || errors.Is(err, claudeconfig.ErrBusy) {
			if writeErr == nil {
				writeErr = fmt.Errorf("%s: %w", c.Path, err)
			}
			return actions, writeErr
		}
		if err != nil {
			continue
		}
		if !removed {
			continue
		}
		actions = append(actions, fmt.Sprintf("%s (%s)", c.Name, c.Path))
	}
	for _, c := range clients {
		if c.Hook == nil {
			continue
		}
		if _, err := os.Stat(c.Hook.Path); err != nil {
			continue
		}
		var changed bool
		_, _, err := claudeconfig.Apply(c.Hook.Path,
			func() ([]byte, error) { return os.ReadFile(c.Hook.Path) }, // #nosec G304 -- fixed client path
			func(b []byte) ([]byte, error) {
				out, err := claudeconfig.RemoveHook(b)
				changed = err == nil && string(out) != string(b)
				return out, err
			}, func(b []byte) error {
				if dryRun {
					return nil
				}
				return removeEmptiedConfig(home, root, c.Hook.Path, b)
			})
		if err == nil && changed {
			actions = append(actions, fmt.Sprintf("%s hook (%s)", c.Name, c.Hook.Path))
		}
	}
	actions = append(actions, cleanStatusLines(home, root, dryRun)...)
	return append(actions, cleanClaudeHooks(home, root, dryRun)...), nil
}

// cleanStatusLines takes GraphLume's status line out of Claude Code's
// settings, where it would otherwise run a command that is gone. A file that
// cannot be read or written is passed over, as a client's config is above.
func cleanStatusLines(home, root string, dryRun bool) []string {
	return cleanStatusLinesAt(claudeSettings(home, root), dryRun)
}

// cleanStatusLinesAt is cleanStatusLines for the settings files named.
func cleanStatusLinesAt(paths []string, dryRun bool) []string {
	var actions []string
	for _, path := range paths {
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

// cleanCurrentProject cleans one project with every part but its processes,
// leaving the git hooks when doHooks is false. The command itself goes through
// runProject; this is the form the tests and older callers use.
func cleanCurrentProject(root, home string, doHooks, dryRun bool) ([]string, error) {
	parts := allParts()
	delete(parts, partProcesses)
	if !doHooks {
		delete(parts, partHooks)
	}
	res := runParts(targetFor("", "", root), home, parts, dryRun)
	return res.texts(), res.Err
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
	end += eolAt(content, end)
	before := content[:start]
	// A block at the end of the file was appended after the separator
	// appendGuidance writes: that comes off with it.
	if end == len(content) {
		before = strings.TrimSuffix(before, guidanceSeparator(eolOf(content)))
	}
	return before + content[end:], true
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

// selfExecutable is the running binary with symlinks resolved. A variable so
// this package's tests can stand in a package-managed path.
var selfExecutable = func() (string, error) {
	execPath, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("resolve executable: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(execPath); err == nil {
		execPath = resolved
	}
	return execPath, nil
}

// cleanBinarySelf removes this binary and, with it, GraphLume's gl: the link
// beside it, or on Windows the gl.exe copy and its marker. It returns the
// binary's path and the gl paths it removed (or, with dryRun, would remove).
func cleanBinarySelf(dryRun bool) (string, []string, error) {
	execPath, err := selfExecutable()
	if err != nil {
		return "", nil, err
	}
	execPath = canonicalExecutable(execPath)
	if pm := packageManagerOf(execPath); pm != "" {
		return execPath, nil, fmt.Errorf("%s was installed by %s; remove it with %s so the package manager's records stay consistent",
			execPath, pm, packageManagerUninstall[pm])
	}
	var short []string
	if link := ownShortLink(execPath); link != "" {
		short = append(short, link)
	}
	if dir := filepath.Dir(execPath); hasShortCopy(dir) {
		short = append(short, filepath.Join(dir, binname.Short+".exe"), filepath.Join(dir, shortCopyMarker))
	}
	if !dryRun {
		if err := os.Remove(execPath); err != nil {
			return execPath, nil, fmt.Errorf("remove binary %s: %w", execPath, err)
		}
		for _, p := range short {
			_ = os.Remove(p) // the binary is gone; gl left behind would only dangle or run stale
		}
	}
	return execPath, short, nil
}

// ownShortLink is the gl beside execPath when it is a link to execPath, the
// one an installer adds; "" when there is none or it is some other gl.
func ownShortLink(execPath string) string {
	link := filepath.Join(filepath.Dir(execPath), binname.Short)
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return ""
	}
	if sameExecutable(link, execPath) {
		return link
	}
	return ""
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
   Target Flag: --processes (or included in --everything)

2. PROJECT CODEBASE ARTIFACTS
   - Directory: <project-root>/.graphlume/
     Contains 'index.db' (SQLite AST & symbol graph), 'workspace.db' (federated
     contracts), 'reindex.lock' (write lock), and 'audit.jsonl' (query logs,
     with its rotated 'audit-*.jsonl' files and 'audit.lock').
   - Git Hooks: .git/hooks/post-commit, post-merge, post-checkout, post-rewrite
     Managed hook blocks tagged '# >>> graphlume post-commit >>>'.
   - Agent Guidance: AGENTS.md, CLAUDE.md, .cursorrules, .windsurfrules, etc.
     Injected guidance blocks tagged '<!-- graphlume:guidance -->'. If the file
     contained only GraphLume guidance, it is deleted cleanly; otherwise, other
     content is preserved byte-for-byte.
   - Project MCP Configs: .mcp.json, .cursor/mcp.json
   Target: Cleaned by default in current project (or all projects with --everything).

3. GLOBAL MACHINE STATE & CACHE
   - Directory: ~/.graphlume/
     Contains 'registry.json' (global project catalog), 'registry.lock' and
     'stores/' (the shared index stores: one per repository, holding the
     committed indexes its worktrees and clones start from). A project's
     .graphlume/store.json names its store; cleaning one project keeps the
     store, which other checkouts use.
   Target Flag: --everything

4. CODING AGENT MCP CONFIGURATIONS
   - Unregisters the "graphlume" entry across all 30+ supported AI tools:
     Cursor, Claude Desktop, Claude Code, VS Code, Zed, Antigravity,
     Cline, Windsurf, Roo, Continue, Junie, mcphub.nvim, and more.
   - Preserves all other MCP servers, tokens, and settings completely untouched.
   Target Flag: --agents (or included in --everything)

5. EXECUTABLE BINARY (SELF-REMOVAL)
   - Removes the 'graphlume' binary from wherever it was installed in PATH
     (e.g., ~/.local/bin/graphlume or $(go env GOPATH)/bin/graphlume).
   Target Flag: --self

HOW TO RECOVER
  If you clean a repository or machine and wish to re-enable GraphLume later:
  1. Re-install binary: go install github.com/sutrakam/graphlume/cmd/graphlume@latest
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
			return "it is your home directory, whose .graphlume is GraphLume's global state; use --everything for a full cleanup"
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
	return writeFileAtomicMode(path, data, 0o600)
}

// writeFileAtomicMode is writeFileAtomic for a file that, when it does not
// exist yet, is created with mode (a hook script 0755, a file of the
// repository's 0644). An existing file keeps its own mode.
//
// A link is followed and its target rewritten, except that a file inside a
// repository is not written through a link that leads out of it
// (refuseWriteOutOfRepository).
func writeFileAtomicMode(path string, data []byte, mode os.FileMode) error {
	if err := refuseWriteOutOfRepository(path); err != nil {
		return err
	}
	target := path
	if lfi, err := os.Lstat(path); err == nil && lfi.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return fmt.Errorf("resolve symlink %s: %w", path, err)
		}
		target = resolved
	}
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
	// The data reaches the disk before the rename and the directory entry
	// after it, so a power loss leaves the old file or the new one, never an
	// empty one.
	if err := safefile.Sync(tmp); err != nil {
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
	if err := os.Rename(name, target); err != nil {
		return err
	}
	return safefile.SyncDir(filepath.Dir(target))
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
