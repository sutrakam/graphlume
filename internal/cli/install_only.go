package cli

import (
	"fmt"
	"github.com/spf13/cobra"
	"sort"
	"strings"
)

// checkOnlyClients refuses an --only (install) or --client (setup) value that
// matches no supported client, as clean --only refuses an unknown part. A
// typo would otherwise filter out every client and be reported as "no coding
// agent was detected".
func checkOnlyClients(home, root string, only []string) error {
	if len(only) == 0 {
		return nil
	}
	clients := mcpClients(home, root)
	seen := map[string]bool{}
	names := make([]string, 0, len(clients))
	for _, c := range clients {
		if !seen[c.Name] {
			seen[c.Name] = true
			names = append(names, c.Name)
		}
	}
	sort.Strings(names)
	for _, o := range only {
		found := false
		for _, n := range names {
			if matchClient(n, []string{o}) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("%w: unknown client %q; the clients are %s (graphlume install --list shows which are detected here)",
				errInvalidArgument, o, strings.Join(names, ", "))
		}
	}
	return nil
}

// pickClients returns the clients named by --client, or by its deprecated
// alias when --client is absent. When both are given the new name wins and a
// warning says the old one was ignored.
func pickClients(cmd *cobra.Command, client, old []string, oldName string) []string {
	if cmd.Flags().Changed("client") {
		if cmd.Flags().Changed(oldName) {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Both --client and --%s were given; using --client.\n", oldName)
		}
		return client
	}
	return old
}
