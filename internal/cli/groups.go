package cli

import "github.com/spf13/cobra"

// ---------------------------------------------------------------- help layout
//
// `graphlume --help` is the first screen a new user reads, and with fifty
// commands in one alphabetical list it answers "what can this do?" with a
// wall. So the commands are grouped by what the reader is trying to get done,
// in the order a new user meets them: set up, ask, change, check health, serve.
//
// The grouping lives in ONE table rather than as a GroupID on each command, so
// the whole layout can be read and reordered in one place, and so
// TestEveryCommandHasAGroup can fail the build when a command is added without
// being placed. An unplaced command falls into cobra's "Additional Commands"
// heading, which is where things go to be overlooked.
//
// # Naming rules for commands (enforced by TestCommandNamesFollowTheConvention)
//
//   - lower case, words joined by hyphens: dead-code, plan-change
//   - a noun for a thing you look at (callers, hotspots, blindspots), a verb or
//     verb-noun for a thing you do (index, rename, plan-change, minimize-diff)
//   - never noun-verb: it is minimize-diff, not diff-minimize
//   - the name an agent tool uses, minus its verb, where one exists:
//     deadcode -> dead-code, blindspots -> blindspots
//   - one name per command, and no aliases: a second spelling is a second
//     thing to document, complete and keep working

const (
	groupSetup  = "setup"
	groupAsk    = "ask"
	groupChange = "change"
	groupHealth = "health"
	groupServe  = "serve"
)

// commandGroups lists the groups in display order.
func commandGroups() []*cobra.Group {
	return []*cobra.Group{
		{ID: groupSetup, Title: "Set up and keep current:"},
		{ID: groupAsk, Title: "Ask the graph:"},
		{ID: groupChange, Title: "Before and after a change:"},
		{ID: groupHealth, Title: "Check the repository and the index:"},
		{ID: groupServe, Title: "Serve agents and integrate:"},
	}
}

// commandGroupOf places every top-level command. Keyed by canonical name.
func commandGroupOf() map[string]string {
	return map[string]string{
		// Set up and keep current.
		"init": groupSetup, "setup": groupSetup, "index": groupSetup, "resolve": groupSetup, "migrate": groupSetup,
		"scip": groupSetup, "indexers": groupSetup, "semantic": groupSetup, "enrich": groupSetup, "logs": groupSetup, "install": groupSetup,
		"agent": groupSetup, "brief": groupSetup, "hooks": groupSetup, "watch": groupSetup, "service": groupSetup, "clean": groupSetup, "uninstall": groupSetup,
		"upgrade":  groupSetup,
		"snapshot": groupSetup, "statusline": groupSetup, "hook": groupSetup,

		// Ask the graph.
		"context": groupAsk, "search": groupAsk, "symbol": groupAsk, "explore": groupAsk,
		"references": groupAsk, "callers": groupAsk, "callees": groupAsk, "why": groupAsk,
		"implementations": groupAsk, "path": groupAsk, "tour": groupAsk, "mentions": groupAsk, "pattern": groupAsk, "tests": groupAsk,
		"outline": groupAsk, "api": groupAsk, "db": groupAsk,
		"config": groupAsk, "deps": groupAsk, "events": groupAsk, "infra": groupAsk,
		"communities": groupAsk, "wiki": groupAsk, "query": groupAsk, "prompt": groupAsk, "scope": groupAsk,
		"trace-lookup": groupAsk,

		// Before and after a change.
		"impact": groupChange, "pr-impact": groupChange, "overlap": groupChange, "plan-change": groupChange, "rename": groupChange,
		"move":   groupChange,
		"owners": groupChange, "compile": groupChange, "verify": groupChange,
		"diff": groupChange, "compat": groupChange, "compare": groupChange, "affected": groupChange, "minimize-diff": groupChange, "handoff": groupChange, "partition": groupChange, "guard": groupChange,

		// Check the repository and the index.
		"status": groupHealth, "doctor": groupHealth, "ps": groupHealth, "reload": groupHealth, "bundle": groupHealth, "languages": groupHealth,
		"blindspots": groupHealth, "edge": groupHealth, "lesson": groupHealth, "invariant": groupHealth, "note": groupHealth, "lock": groupHealth, "dead-code": groupHealth, "deprecated": groupHealth, "hotspots": groupHealth,
		"bus-factor": groupHealth, "arch": groupHealth, "policy": groupHealth, "accuracy": groupHealth, "bench": groupHealth,
		"vulns": groupHealth, "coverage": groupHealth, "du": groupHealth, "gc": groupHealth,

		// Serve agents and integrate.
		"serve": groupServe, "tool": groupServe, "stats": groupServe, "audit": groupServe, "ui": groupServe, "view": groupServe,
		"system": groupServe, "trace": groupServe, "traces": groupServe, "export": groupServe, "pack": groupServe,
		"docs": groupServe, "docs-check": groupHealth, "report": groupServe, "sbom": groupServe, "ci": groupServe,
		"workspace": groupServe, "discover": groupServe, "gain": groupServe, "exec": groupServe,
	}
}

// ungroupedCommands are deliberately left under "Additional Commands":
// housekeeping a reader does not need in order to understand the product.
func ungroupedCommands() map[string]bool {
	return map[string]bool{"version": true, "licenses": true, "help": true, "completion": true, "auto-index": true, "upkeep": true}
}

// applyCommandGroups registers the groups and assigns each command to its own.
func applyCommandGroups(root *cobra.Command) {
	root.AddGroup(commandGroups()...)
	placed := commandGroupOf()
	for _, c := range root.Commands() {
		if id, ok := placed[c.Name()]; ok {
			c.GroupID = id
		}
	}
}
