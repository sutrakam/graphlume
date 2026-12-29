package cli

import "github.com/spf13/cobra"

// shortHelpCommands are the commands default --help lists. Everything else
// still runs; `graphlume help --all` lists it.
func shortHelpCommands() map[string]bool {
	return map[string]bool{
		"init": true, "index": true, "resolve": true, "indexers": true, "setup": true,
		"status": true, "doctor": true,
		"context": true, "search": true, "symbol": true, "explore": true,
		"callers": true, "callees": true, "references": true, "tests": true,
		"impact": true, "plan-change": true, "api": true,
		"serve": true, "tool": true,
		"help": true, "completion": true,
	}
}

func applyShortHelp(root *cobra.Command) {
	short := shortHelpCommands()
	for _, c := range root.Commands() {
		if !short[c.Name()] {
			c.Hidden = true
		}
	}
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	for _, c := range root.Commands() {
		if c.Name() != "help" {
			continue
		}
		var all bool
		c.Flags().BoolVar(&all, "all", false, "list every command")
		orig := c.Run
		c.Run = func(cmd *cobra.Command, args []string) {
			if all {
				for _, sub := range root.Commands() {
					sub.Hidden = false
				}
			}
			if orig != nil {
				orig(cmd, args)
				return
			}
			_ = root.Help()
		}
	}
}
