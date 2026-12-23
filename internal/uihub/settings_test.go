package uihub

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEffectiveConfigEndpoint: the settings view reads the effective values
// with the layer that decided each, and the warnings raised when the
// repository asked for more than the user allows. It is read-only.
func TestEffectiveConfigEndpoint(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "config.yml"), []byte("context:\n  max_symbols: 300\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newHub(t)
	root := h.rootOf(t, h.ids.indexed)
	if err := os.WriteFile(filepath.Join(root, ".graphlume.yml"), []byte("context:\n  max_files: 40\n  max_lines: 999999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	base := "/p/" + h.ids.indexed + "/api/v1/config"
	code, body := h.do(t, http.MethodGet, base, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	var a struct {
		Values []struct{ Key, Value, Layer string } `json:"values"`
		Warns  []string                             `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(body), &a); err != nil {
		t.Fatal(err)
	}
	got := map[string][2]string{}
	for _, v := range a.Values {
		got[v.Key] = [2]string{v.Value, v.Layer}
	}
	if got["context.max_files"] != [2]string{"40", "repo"} {
		t.Fatalf("max_files: %v in %s", got["context.max_files"], body)
	}
	if got["context.max_symbols"] != [2]string{"300", "user"} {
		t.Fatalf("max_symbols: %v", got["context.max_symbols"])
	}
	if got["mcp.profile"][1] != "default" {
		t.Fatalf("profile: %v", got["mcp.profile"])
	}
	if len(a.Warns) == 0 || !strings.Contains(strings.Join(a.Warns, " "), "context.max_lines") {
		t.Fatalf("the clamp of max_lines must be reported: %v", a.Warns)
	}
	if code, _ := h.do(t, http.MethodPost, base, nil); code == http.StatusOK {
		t.Fatal("the endpoint must be read-only")
	}
}
