package regression

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/cli"
)

// graphlume runs the CLI in-process against root and returns stdout.
func graphlume(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := cli.NewRoot()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(append([]string{"--project", root, "--quiet"}, args...))
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("graphlume %s: %v\n%s", strings.Join(args, " "), err, out.String())
	}
	return out.String()
}

// indexProject runs init, index and resolve on root.
func indexProject(t *testing.T, root string) {
	t.Helper()
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	graphlume(t, root, "init")
	graphlume(t, root, "index")
	graphlume(t, root, "resolve")
}

// writeFile writes body at rel under root, creating directories.
func writeFile(t *testing.T, root, rel, body string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
