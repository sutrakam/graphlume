package cli

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

// The MCPB bundle's text tells a user which graphlume command to run first.
// Every "graphlume <command> [--flag]" it names must exist in the CLI, and the
// first-run command must be the one the user guide documents: init --all.
func TestMCPBManifestCommandsExist(t *testing.T) {
	var manifest map[string]any
	if err := json.Unmarshal([]byte(repoFile(t, "packaging/mcpb/manifest.json")), &manifest); err != nil {
		t.Fatal(err)
	}

	var texts []string
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			texts = append(texts, x)
		case map[string]any:
			for _, child := range x {
				walk(child)
			}
		case []any:
			for _, child := range x {
				walk(child)
			}
		}
	}
	walk(manifest)

	// "graphlume <word>" where <word> is a subcommand of the root is a
	// command mention; other prose ("graphlume indexes ...") is skipped.
	mention := regexp.MustCompile(`graphlume ([a-z][a-z-]*)((?: --?[a-z][a-z-]*)*)`)
	root := NewRoot()
	known := map[string]bool{}
	for _, c := range root.Commands() {
		known[c.Name()] = true
	}
	seen := 0
	for _, text := range texts {
		for _, m := range mention.FindAllStringSubmatch(text, -1) {
			if !known[m[1]] {
				continue
			}
			seen++
			cmd, _, err := root.Find([]string{m[1]})
			if err != nil {
				t.Errorf("manifest names %q: %v", m[0], err)
				continue
			}
			for _, tok := range strings.Fields(m[2]) {
				name := strings.TrimLeft(tok, "-")
				if cmd.Flags().Lookup(name) == nil && cmd.InheritedFlags().Lookup(name) == nil {
					t.Errorf("manifest names %q, but %s has no --%s flag", strings.TrimSpace(m[0]), cmd.CommandPath(), name)
				}
			}
		}
	}
	if seen == 0 {
		t.Fatal("the manifest names no graphlume command; the check would pass vacuously")
	}

	const firstRun = "graphlume init --all"
	var user struct {
		UserConfig map[string]struct {
			Description string `json:"description"`
		} `json:"user_config"`
	}
	if err := json.Unmarshal([]byte(repoFile(t, "packaging/mcpb/manifest.json")), &user); err != nil {
		t.Fatal(err)
	}
	if d := user.UserConfig["repository"].Description; !strings.Contains(d, firstRun) {
		t.Errorf("user_config.repository says %q, want it to name %q as the first-run command the user guide documents", d, firstRun)
	}
}
