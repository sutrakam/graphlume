package cli

import (
	"fmt"
	"os"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
	"github.com/spf13/cobra"
)

// registerProcess records a long-running command for `graphlume ps`. Failing
// to is logged, never fatal: the registry is a convenience.
func registerProcess(g *Global, command, addr, reloads string) func() {
	done, err := procreg.Register(procreg.Entry{
		Command: command, Project: g.Config().RepoRoot, Addr: addr, Version: Version, Reloads: reloads,
	})
	if err != nil {
		g.Log().Debug("could not record this process for graphlume ps", "error", err)
		return done
	}
	// Answer `graphlume ps profile`, through the registry's control file.
	root := g.Config().RepoRoot
	stop := procreg.ServeProfiles(func(r procreg.ProfileRequest) (string, error) { return writeRequestedProfile(root, r) })
	return func() { stop(); done() }
}

func newPsCmd(g *Global) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "ps",
		Short: "List the GraphLume servers, watchers and enrichers running",
		Long: `Lists the long-running GraphLume processes this user has started: MCP
servers (serve), watchers (watch), portals (ui) and background compiler
enrichment (enrich), with the project, the address they listen on and how long
they have run. Only this project's, unless --all.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			entries, err := procreg.List()
			if err != nil {
				return err
			}
			root := g.Config().RepoRoot
			var out []procreg.Entry
			for _, e := range entries {
				if all || e.Project == root {
					out = append(out, e)
				}
			}
			if g.JSON {
				if out == nil {
					out = []procreg.Entry{}
				}
				return emitJSON(cmd.OutOrStdout(), map[string]any{"processes": out})
			}
			w := cmd.OutOrStdout()
			if len(out) == 0 {
				where := "for this project"
				if all {
					where = "for this user"
				}
				_, _ = fmt.Fprintf(w, "No GraphLume server, watcher or enricher is running %s.\n", where)
				return nil
			}
			tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "PID\tCOMMAND\tADDRESS\tUP\tVERSION\tPROJECT")
			for _, e := range out {
				up := time.Since(time.Unix(e.Started, 0)).Round(time.Second)
				addr := e.Addr
				if addr == "" {
					addr = "-"
				}
				_, _ = fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\n", e.PID, e.Command, addr, up, e.Version, e.Project)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "list every project's, not only this one's")
	cmd.AddCommand(newPsStopCmd(g), newPsProfileCmd(g))
	return cmd
}

func newReloadCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "reload [pid]",
		Short: "Make a running shared server read its tokens file again",
		Long: `Asks this project's running 'serve --tokens-file' servers (or the one with
the given pid) to read the tokens file again, without dropping a connection:
added tokens work at once, removed or expired ones are refused on their next
request. A file that no longer parses leaves the loaded tokens in place, and
the server's log says why.

Nothing else needs a reload: every server reads the index afresh for each
answer. The command is Unix-only; a Windows server reads the file again within 5 seconds of a change.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !reloadSupported {
				return sendReload(0)
			}
			entries, err := procreg.List()
			if err != nil {
				return err
			}
			want := 0
			if len(args) == 1 {
				if want, err = strconv.Atoi(args[0]); err != nil || want <= 0 {
					return fmt.Errorf("reload %q: give a pid from graphlume ps", args[0])
				}
			}
			root := g.Config().RepoRoot
			w := cmd.OutOrStdout()
			sent := 0
			// reloaded is the --json answer: each server asked to read its
			// file again.
			reloaded := []map[string]any{}
			for _, e := range entries {
				if e.PID == os.Getpid() || (want != 0 && e.PID != want) || (want == 0 && e.Project != root) {
					continue
				}
				if e.Reloads == "" {
					if want != 0 {
						return fmt.Errorf("pid %d (%s) has nothing to reload: only a server started with --tokens-file does", e.PID, e.Command)
					}
					continue
				}
				if err := sendReload(e.PID); err != nil {
					return fmt.Errorf("pid %d: %w", e.PID, err)
				}
				if g.JSON {
					reloaded = append(reloaded, map[string]any{"pid": e.PID, "command": e.Command, "addr": e.Addr, "file": e.Reloads})
				} else {
					_, _ = fmt.Fprintf(w, "Asked pid %d (%s %s) to read its %s again.\n", e.PID, e.Command, e.Addr, e.Reloads)
				}
				sent++
			}
			if sent == 0 && want != 0 {
				return fmt.Errorf("no GraphLume process with pid %d is running (graphlume ps --all lists them)", want)
			}
			if g.JSON {
				return emitJSON(w, map[string]any{"reloaded": reloaded})
			}
			if sent == 0 {
				_, _ = fmt.Fprintln(w, "No server here has anything to reload: only 'serve --tokens-file' reads a file it can read again. "+
					"Every server reads the index afresh for each answer.")
			}
			return nil
		},
	}
}
