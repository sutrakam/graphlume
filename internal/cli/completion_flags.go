package cli

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

// confidenceTiers are the values --min-confidence accepts.
var confidenceTiers = []string{"exact", "high", "medium", "low"}

// formatsByCommand lists the --format values of the commands that have a
// fixed set, by command path. export builds its own list from the exporters.
var formatsByCommand = map[string][]string{
	"graphlume ci check":     {"markdown", "sarif", "json"},
	"graphlume policy check": {"text", "json", "sarif"},
	"graphlume guard diff":   {"text", "json", "sarif"},
	"graphlume pack":         {"xml", "markdown", "json"},
	"graphlume infra":        {"dockerfile", "compose", "kubernetes", "helm", "terraform"},
}

// registerCompletions gives the flags and arguments whose values come from a
// fixed set or from the registry a shell completion. It walks the finished
// command tree, so each command keeps declaring only its flags.
func registerCompletions(root *cobra.Command) {
	walkCommands(root, func(c *cobra.Command) {
		fixed := func(name string, values func() []string) {
			if c.Flags().Lookup(name) != nil {
				_ = c.RegisterFlagCompletionFunc(name, func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
					return values(), cobra.ShellCompDirectiveNoFileComp
				})
			}
		}
		fixed("profile", profileNames)
		fixed("min-confidence", func() []string { return confidenceTiers })
		fixed("accuracy", accuracyNames)
		fixed("client", clientNames)
		if c.Name() == "install" {
			fixed("only", clientNames)
		}
		switch c.Name() {
		case "export":
			fixed("format", func() []string { return strings.Split(formatList(), "|") })
		case "clean":
			fixed("only", func() []string { return partNameList() })
			fixed("keep", func() []string { return partNameList() })
			fixed("target", registryIDs)
			fixed("project", registryIDs)
		default:
			if v, ok := formatsByCommand[c.CommandPath()]; ok {
				fixed("format", func() []string { return v })
			}
		}
		switch c.CommandPath() {
		case "graphlume ui attach":
			c.ValidArgsFunction = completeOnce(registryIDs)
		case "graphlume logs":
			c.ValidArgsFunction = completeOnce(logNames)
		}
	})
}

func walkCommands(c *cobra.Command, fn func(*cobra.Command)) {
	fn(c)
	for _, sub := range c.Commands() {
		walkCommands(sub, fn)
	}
}

// completeOnce completes only the first positional argument.
func completeOnce(values func() []string) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return values(), cobra.ShellCompDirectiveNoFileComp
	}
}

func profileNames() []string {
	return []string{string(config.MCPMinimal), string(config.MCPStandard), string(config.MCPFull), string(config.MCPCompact)}
}

func accuracyNames() []string {
	return []string{string(config.AccuracyFast), string(config.AccuracyAuto), string(config.AccuracyExact)}
}

func partNameList() []string {
	out := make([]string, 0, len(cleanParts))
	for _, p := range cleanParts {
		out = append(out, string(p))
	}
	return out
}

// clientNames are the coding agents GraphLume can register in, by name.
func clientNames() []string {
	home, _ := os.UserHomeDir()
	root, _ := os.Getwd()
	seen := map[string]bool{}
	var out []string
	for _, c := range mcpClients(home, root) {
		if !seen[c.Name] {
			seen[c.Name] = true
			out = append(out, c.Name)
		}
	}
	sort.Strings(out)
	return out
}

// registryIDs are the registered projects' ids, each with its name as the
// shell's description. A missing or unreadable registry completes nothing.
func registryIDs() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	reg, err := multirepo.LoadGlobalRegistry(home)
	if err != nil || reg == nil {
		return nil
	}
	out := make([]string, 0, len(reg.Projects))
	for _, p := range reg.Projects {
		if p.Name != "" {
			out = append(out, p.ID+"\t"+p.Name)
		} else {
			out = append(out, p.ID)
		}
	}
	return out
}

// logNames are the logs `graphlume logs` can show: the ones in the current
// project's logs directory, plus the two it always writes.
func logNames() []string {
	names := map[string]bool{"enrich": true, "auto-index": true}
	if root, err := os.Getwd(); err == nil {
		dir := filepath.Join(filepath.Dir(projectIndexPath(root)), "logs")
		if entries, err := os.ReadDir(dir); err == nil {
			for _, e := range entries {
				if strings.HasSuffix(e.Name(), ".log") {
					names[strings.TrimSuffix(e.Name(), ".log")] = true
				}
			}
		}
	}
	out := make([]string, 0, len(names))
	for n := range names {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
