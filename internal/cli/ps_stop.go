package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
	"github.com/spf13/cobra"
)

// listProcesses is the registry read; a seam for tests.
var listProcesses = procreg.List

// stopMatching asks every registered process that match accepts to finish
// and reports each. The registry holds only this user's processes, and
// procreg.List drops an entry whose pid is no longer the GraphLume command it
// names, so a stale or reused pid is never signalled. The caller's own
// process is never stopped.
func stopMatching(cmd *cobra.Command, g *Global, match func(procreg.Entry) bool, none string) error {
	entries, err := listProcesses()
	if err != nil {
		return err
	}
	stopped := []map[string]any{}
	w := cmd.OutOrStdout()
	for _, e := range entries {
		if e.PID == os.Getpid() || !match(e) {
			continue
		}
		if err := terminateProcess(e.PID); err != nil {
			return fmt.Errorf("stop pid %d (%s): %w", e.PID, e.Command, err)
		}
		stopped = append(stopped, map[string]any{"pid": e.PID, "command": e.Command, "project": e.Project})
		if !g.JSON {
			_, _ = fmt.Fprintf(w, "Asked pid %d (%s, %s) to stop.\n", e.PID, e.Command, e.Project)
		}
	}
	if g.JSON {
		return emitJSON(w, map[string]any{"stopped": stopped})
	}
	if len(stopped) == 0 {
		return fmt.Errorf("%s (graphlume ps --all lists what is running)", none)
	}
	return nil
}

// repoArgPath resolves a repo argument to the absolute path the registry
// records.
func repoArgPath(arg string) string {
	if abs, err := filepath.Abs(arg); err == nil {
		return abs
	}
	return arg
}

func newPsStopCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "stop <pid|repo>",
		Short: "Stop a running GraphLume server, watcher or enricher",
		Long: `Asks a process listed by 'graphlume ps' to finish: the one with the given
pid, or every one running for the given repository path. Only processes this
user started and that the registry still lists are touched; any other pid is
refused.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if pid, err := strconv.Atoi(args[0]); err == nil {
				if pid <= 0 {
					return fmt.Errorf("stop %q: give a pid from graphlume ps", args[0])
				}
				return stopMatching(cmd, g, func(e procreg.Entry) bool { return e.PID == pid },
					fmt.Sprintf("no GraphLume process with pid %d is running", pid))
			}
			repo := repoArgPath(args[0])
			return stopMatching(cmd, g, func(e procreg.Entry) bool { return e.Project == repo },
				fmt.Sprintf("no GraphLume process is running for %s", repo))
		},
	}
}

func newWatchStopCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "stop [repo]",
		Short: "Stop the running watcher for a repository",
		Long: `Asks the 'graphlume watch' process for this project, or for the given
repository path, to finish. Servers and other commands are left alone; use
'graphlume ps stop' for those.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			repo := g.Config().RepoRoot
			if len(args) == 1 {
				repo = repoArgPath(args[0])
			}
			return stopMatching(cmd, g, func(e procreg.Entry) bool { return e.Command == "watch" && e.Project == repo },
				fmt.Sprintf("no watcher is running for %s", repo))
		},
	}
}
