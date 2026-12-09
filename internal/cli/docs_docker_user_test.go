package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDocsDockerExamplesHaveUser: a bind-mounted checkout is owned by the host
// user, so a container left on its built-in uid cannot write .graphlume on
// Linux. Every `docker run` example that mounts the repository must therefore
// pass --user, and the registry and catalog entries must pass it too.
func TestDocsDockerExamplesHaveUser(t *testing.T) {
	parallelTest(t)
	const user = `--user "$(id -u):$(id -g)"`
	root := filepath.Join("..", "..")
	for _, rel := range []string{
		"README.md",
		"docs/USER_GUIDE.md",
		"docs/getting-started/installation.md",
		"Dockerfile",
		"Dockerfile.full",
	} {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		// Join backslash continuations so a wrapped command is one line.
		text := strings.ReplaceAll(string(data), "\\\n", " ")
		for i, line := range strings.Split(text, "\n") {
			l := strings.TrimLeft(strings.TrimSpace(line), "# ")
			if strings.HasPrefix(l, "docker run") && strings.Contains(l, "/workspace") && !strings.Contains(l, user) {
				t.Errorf("%s:%d: docker run example mounts /workspace without %s: %s", rel, i+1, user, l)
			}
		}
	}

	srv, err := os.ReadFile(filepath.Join(root, "server.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(srv), `"--user"`) {
		t.Error(`server.json: the oci package has no "--user" runtime argument`)
	}
	cat, err := os.ReadFile(filepath.Join(root, "packaging", "docker-mcp", "server.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cat), "user:") {
		t.Error("packaging/docker-mcp/server.yaml: no user entry in config")
	}
	for _, rel := range []string{"Dockerfile", "Dockerfile.full"} {
		d, _ := os.ReadFile(filepath.Join(root, rel))
		if !strings.Contains(string(d), "HOME=/home/graphlume") {
			t.Errorf("%s does not set HOME=/home/graphlume", rel)
		}
	}
	d, _ := os.ReadFile(filepath.Join(root, "Dockerfile"))
	if !strings.Contains(string(d), "chmod 1777 /rootfs/tmp /rootfs/home/graphlume") {
		t.Error("Dockerfile: /home/graphlume is not chmod 1777, so an arbitrary uid cannot write HOME")
	}
	// The release smoke test runs the image as an arbitrary uid as shipped: an
	// overridden HOME would skip exactly the behaviour checked above.
	rel, _ := os.ReadFile(filepath.Join(root, ".github", "workflows", "release.yml"))
	if n := strings.Count(string(rel), "--user 12345:12345 -v"); n < 2 {
		t.Errorf("release.yml: want both image smoke tests to run init as uid 12345 with the image's own HOME, found %d", n)
	}
	if strings.Contains(string(rel), "-e HOME=") {
		t.Error("release.yml: an image smoke test overrides HOME, so the image's own HOME is never tested")
	}
}
