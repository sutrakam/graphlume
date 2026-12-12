package cli

import (
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// smithery.yaml declares the stdio start command. Smithery reads configSchema
// and commandFunction under startCommand; the command must be the binary name
// and every token of the arguments must be a flag or subcommand the CLI has.
func TestSmitheryConfigValid(t *testing.T) {
	var m struct {
		StartCommand struct {
			Type            string         `yaml:"type"`
			ConfigSchema    map[string]any `yaml:"configSchema"`
			CommandFunction string         `yaml:"commandFunction"`
		} `yaml:"startCommand"`
		ConfigSchema    map[string]any `yaml:"configSchema"`
		CommandFunction string         `yaml:"commandFunction"`
	}
	if err := yaml.Unmarshal([]byte(repoFile(t, "smithery.yaml")), &m); err != nil {
		t.Fatal(err)
	}
	if m.ConfigSchema != nil || m.CommandFunction != "" {
		t.Error("configSchema and commandFunction must sit under startCommand, not at the top level")
	}
	if m.StartCommand.Type != "stdio" {
		t.Errorf("startCommand.type %q, want stdio", m.StartCommand.Type)
	}
	if m.StartCommand.ConfigSchema["type"] != "object" {
		t.Errorf("configSchema.type %v, want object", m.StartCommand.ConfigSchema["type"])
	}
	props, _ := m.StartCommand.ConfigSchema["properties"].(map[string]any)
	if _, ok := props["projectPath"]; !ok {
		t.Error("configSchema.properties has no projectPath")
	}

	fn := m.StartCommand.CommandFunction
	if !strings.HasPrefix(strings.TrimSpace(fn), "(config) =>") {
		t.Fatalf("commandFunction must be a (config) => ... function, got %q", fn)
	}
	root := NewRoot()
	tokens := regexp.MustCompile(`'([^']*)'`).FindAllStringSubmatch(fn, -1)
	if len(tokens) == 0 {
		t.Fatal("commandFunction has no quoted command or arguments")
	}
	if command := tokens[0][1]; command != root.Name() {
		t.Errorf("command %q, want the CLI binary %q", command, root.Name())
	}
	for _, tok := range tokens[1:] {
		arg := tok[1]
		if strings.HasPrefix(arg, "-") {
			name := strings.TrimLeft(arg, "-")
			if root.PersistentFlags().Lookup(name) == nil && root.Flags().Lookup(name) == nil {
				t.Errorf("argument %q is not a flag of the CLI", arg)
			}
			continue
		}
		sub, _, err := root.Find([]string{arg})
		if err != nil || sub == root || sub.Name() != arg {
			t.Errorf("argument %q is not a subcommand of the CLI", arg)
		}
	}
}
