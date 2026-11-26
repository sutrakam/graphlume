package dx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestIDEManifestPreservesUserConfig(t *testing.T) {
	tmpDir := t.TempDir()
	targetPath := filepath.Join(tmpDir, ".mcp.json")

	// Pre-existing user config with custom server
	existing := MCPConfig{
		MCPServers: map[string]MCPServerEntry{
			"custom_tool": {
				Command: "my-custom-cli",
				Args:    []string{"run"},
			},
		},
	}
	data, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(targetPath, data, 0644); err != nil {
		t.Fatal(err)
	}

	// Run manifest generator twice
	for i := 0; i < 2; i++ {
		err := GenerateIDEManifests(tmpDir, []string{targetPath})
		if err != nil {
			t.Fatalf("run %d: GenerateIDEManifests failed: %v", i, err)
		}
	}

	// Read back and assert both custom_tool and graphlume are present
	readBack, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	var res MCPConfig
	if err := json.Unmarshal(readBack, &res); err != nil {
		t.Fatal(err)
	}

	if _, ok := res.MCPServers["custom_tool"]; !ok {
		t.Errorf("existing user server 'custom_tool' was deleted or lost")
	}
	if entry, ok := res.MCPServers["graphlume"]; !ok {
		t.Errorf("graphlume server was not registered")
	} else if entry.Command != "graphlume" {
		t.Errorf("unexpected command: %s", entry.Command)
	}
}
