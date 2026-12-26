package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The tools that read a file from disk redact it by its format and as a
// whole: a Secret's entry is one even where the line that says so is not
// among the lines shown.
func TestDiskReadersRedactByFormat(t *testing.T) {
	parallelTest(t)
	const secret = "fakewombat7data"
	files := map[string]string{
		"deploy/secret.yaml": "kind: Secret\nmetadata:\n  name: main\ndata:\n  ordinary: " + secret + "\n",
		"settings.xml":       "<config>\n<password>" + secret + "</password>\n</config>\n",
		"Dockerfile":         "FROM alpine\nENV DB_PASSWORD " + secret + "\n",
	}
	root := t.TempDir()
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	srv := serverFor(t, func(b *indexBuilder) {
		b.fileText("deploy/secret.yaml", "yaml", files["deploy/secret.yaml"])
	}, withRepoRoot(root))
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"outline", map[string]any{"path": "deploy/secret.yaml"}},
		{"outline", map[string]any{"path": "settings.xml"}},
		{"outline", map[string]any{"path": "Dockerfile"}},
		{"skeleton", map[string]any{"path": "deploy/secret.yaml"}},
		{"skeleton", map[string]any{"path": "Dockerfile"}},
		{"search", map[string]any{"query": "ordinary"}},
		{"search", map[string]any{"query": secret}},
	} {
		res := callTool(t, srv.sess, c.tool, c.args)
		if text := strings.ReplaceAll(resultText(res), "\""+secret+"\"", ""); strings.Contains(text, secret) {
			t.Errorf("%s %v printed the credential:\n%s", c.tool, c.args, text)
		}
	}

	src := files["deploy/secret.yaml"]
	f := repoFile{Rel: "deploy/secret.yaml", ResolvedRel: "deploy/secret.yaml", Src: []byte(src)}
	if got := numberedLines(f.redacted(src), 4, 5); strings.Contains(got, secret) || !strings.Contains(got, "ordinary:") {
		t.Errorf("a cited range of a Secret reads:\n%s", got)
	}
}
