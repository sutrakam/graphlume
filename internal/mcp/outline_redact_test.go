package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// outline, skeleton and search serve an ordinary file's text with its
// credentials redacted, as the index holds them; outline applied only the
// path rule and the value mask (as the CLI's outline did, fixed there too).
func TestOutlineSkeletonAndSearchRedactCredentialsInAnOrdinaryFile(t *testing.T) {
	parallelTest(t)
	token := "ghp_" + "F4k3T0kenQ9x7Zr2Lm8Vb5Ny1Wc6Dj3Hs0Pa"
	files := map[string]string{
		"app/settings.py": "GITHUB_TOKEN = \"" + token + "\"\n\ndef boot():\n    return GITHUB_TOKEN\n",
		"docs/README.md":  "# Setup\n\n## Rotate " + token + " now\n\nUse `" + token + "` here.\n",
	}
	root := t.TempDir()
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fs := serverFor(t, func(b *indexBuilder) {
		b.fileText("app/settings.py", "python", files["app/settings.py"])
		b.fileText("docs/README.md", "markdown", files["docs/README.md"])
	}, withRepoRoot(root))
	calls := []struct {
		tool string
		args map[string]any
	}{
		{"outline", map[string]any{"path": "app/settings.py"}},
		{"outline", map[string]any{"path": "docs/README.md"}},
		{"skeleton", map[string]any{"path": "app/settings.py"}},
		{"skeleton", map[string]any{"path": "docs/README.md"}},
		{"search", map[string]any{"query": "Rotate"}},
		{"search", map[string]any{"query": "GITHUB_TOKEN"}},
	}
	for _, c := range calls {
		res := callTool(t, fs.sess, c.tool, c.args)
		text := resultText(res)
		if res.IsError || !strings.Contains(text, "REDACTED") {
			t.Errorf("%s %v served no redacted text to check:\n%s", c.tool, c.args, text)
		}
		if strings.Contains(text, "F4k3T0ken") {
			t.Errorf("%s %v printed the credential:\n%s", c.tool, c.args, text)
		}
		if sc := res.StructuredContent; sc != nil {
			if b, _ := json.Marshal(sc); strings.Contains(string(b), "F4k3T0ken") {
				t.Errorf("%s %v: structuredContent holds the credential", c.tool, c.args)
			}
		}
	}
}
