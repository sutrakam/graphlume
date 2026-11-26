package dx

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// MCPConfig describes the top-level structure of .mcp.json or equivalent.
type MCPConfig struct {
	MCPServers map[string]MCPServerEntry `json:"mcpServers"`
}

// MCPServerEntry describes a single MCP server command configuration.
type MCPServerEntry struct {
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// GenerateIDEManifests merges or creates MCP server configurations for the given IDE targets
// without overwriting existing user-defined servers.
func GenerateIDEManifests(repoRoot string, ides []string) error {
	defaultServer := MCPServerEntry{
		Command: "graphlume",
		Args:    []string{"serve"},
	}

	targets := ides
	if len(targets) == 0 || (len(targets) == 1 && targets[0] == "all") {
		targets = []string{
			filepath.Join(repoRoot, ".mcp.json"),
			filepath.Join(repoRoot, ".cursor", "mcp.json"),
			filepath.Join(repoRoot, ".vscode", "mcp.json"),
		}
	}

	for _, targetPath := range targets {
		if err := mergeConfig(targetPath, "graphlume", defaultServer); err != nil {
			return fmt.Errorf("configure %s: %w", targetPath, err)
		}
	}
	return nil
}

func mergeConfig(path string, serverName string, entry MCPServerEntry) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}

	cfg := MCPConfig{
		MCPServers: make(map[string]MCPServerEntry),
	}

	if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
		_ = json.Unmarshal(data, &cfg)
		if cfg.MCPServers == nil {
			cfg.MCPServers = make(map[string]MCPServerEntry)
		}
	}

	// Idempotently add or keep graphlume server
	if _, exists := cfg.MCPServers[serverName]; !exists {
		cfg.MCPServers[serverName] = entry
	}

	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(out, '\n'), 0644)
}
