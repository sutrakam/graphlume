package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// `graphlume outline <file>` is held to the repository the way the MCP
// outline and skeleton tools are: an absolute path outside it, a ".." path
// and a symlink that leads out are refused with an error that names the fix,
// and the file outside is never printed.
func TestOutlineRefusesFilesOutsideTheRepository(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	const inside = "package pkg\n\n// Add adds.\nfunc Add(a, b int) int {\n\treturn a + b\n}\n"
	writeFiles(t, root, map[string]string{"pkg/a.go": inside})

	outsideDir := t.TempDir()
	if r, err := filepath.EvalSymlinks(outsideDir); err == nil {
		outsideDir = r
	}
	outside := filepath.Join(outsideDir, "private.go")
	must(t, os.WriteFile(outside, []byte("package private\n\nfunc OutsideSecret() int {\n\treturn 42\n}\n"), 0o600))
	relOut, err := filepath.Rel(root, outside)
	must(t, err)
	linked := filepath.Join(root, "pkg", "linked.go")
	symlinkOK := os.Symlink(outside, linked) == nil

	t.Run("control: inside, relative and absolute", func(t *testing.T) {
		for _, p := range []string{"pkg/a.go", filepath.Join(root, "pkg", "a.go")} {
			out, err := run(t, root, "outline", p)
			if err != nil || !strings.Contains(out, "func Add(a, b int) int") {
				t.Errorf("outline %s: %v\n%s", p, err, out)
			}
		}
	})

	cases := map[string]string{
		"absolute outside": outside,
		"dot-dot":          relOut,
	}
	if symlinkOK {
		cases["symlink out"] = "pkg/linked.go"
	}
	for name, arg := range cases {
		t.Run(name, func(t *testing.T) {
			out, err := run(t, root, "outline", arg)
			if err == nil {
				t.Fatalf("outline %s succeeded:\n%s", arg, out)
			}
			if strings.Contains(out, "OutsideSecret") {
				t.Errorf("the file outside the repository was printed:\n%s", out)
			}
			msg := err.Error()
			if !strings.Contains(msg, "outside the repository") || !strings.Contains(msg, "--project") {
				t.Errorf("the refusal must say why and name the fix: %v", err)
			}
		})
	}

	t.Run("tool state", func(t *testing.T) {
		writeFiles(t, root, map[string]string{".git/config": "[remote \"origin\"]\n\turl = https://user:tok@example.com/x\n"})
		out, err := run(t, root, "outline", ".git/config")
		if err == nil || strings.Contains(out, "tok@") {
			t.Fatalf("outline of .git/config was served: %v\n%s", err, out)
		}
	})
}
