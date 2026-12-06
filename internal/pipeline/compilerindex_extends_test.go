package pipeline

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The tsconfig "extends" chain is read for the cache key. It is repository
// content, so nothing it names outside the repository is read: not by "..",
// not through a link. A link that leaves the repository is cut there and the
// key records a fixed marker in place of the file's digest.

func writeFiles(t *testing.T, base string, files map[string]string) {
	t.Helper()
	for p, content := range files {
		full := filepath.Join(base, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func extendsLines(configs []string) []string {
	var out []string
	for _, c := range configs {
		if strings.HasPrefix(c, "extends:") {
			out = append(out, c)
		}
	}
	return out
}

func TestTsconfigExtendsChainStaysInTheRepository(t *testing.T) {
	outer := t.TempDir()
	root := filepath.Join(outer, "repo")
	writeFiles(t, outer, map[string]string{
		"secret.json":                                      `{"compilerOptions":{"strict":true}}`,
		"repo/tsconfig.json":                               `{"extends": "./configs/base.json"}`,
		"repo/configs/base.json":                           `{"extends": "../../secret.json"}`,
		"repo/pkg/tsconfig.json":                           `{"extends": "../../secret"}`,
		"repo/nm/tsconfig.json":                            `{"extends": "../node_modules/@tsconfig/node20/tsconfig.json"}`,
		"repo/node_modules/@tsconfig/node20/tsconfig.json": `{"compilerOptions":{}}`,
	})

	before, _ := buildInputLines(root, root)
	got := extendsLines(before)
	if len(got) != 2 {
		t.Fatalf("extends lines %q: want base.json and a marker for the file outside", got)
	}
	if !strings.HasPrefix(got[0], "extends:configs/base.json\x00") || strings.HasSuffix(got[0], outsideRepository) {
		t.Errorf("the in-repository link is not hashed: %q", got[0])
	}
	if got[1] != "extends:../secret.json\x00"+outsideRepository {
		t.Errorf("the link outside the repository is %q, want the marker", got[1])
	}
	digest := buildInputsDigest(root, root)
	if err := os.WriteFile(filepath.Join(outer, "secret.json"), []byte(`{"compilerOptions":{"strict":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if buildInputsDigest(root, root) != digest {
		t.Error("the build-inputs digest depends on a file outside the repository")
	}

	// Without ".json", outside the repository: cut on the text, and not even
	// probed for a ".json" file there.
	pkg, _ := buildInputLines(root, filepath.Join(root, "pkg"))
	if got := extendsLines(pkg); len(got) != 1 || got[0] != "extends:../secret\x00"+outsideRepository {
		t.Errorf("pkg extends lines %q, want only the marker", got)
	}

	// node_modules inside the repository is followed.
	nm, _ := buildInputLines(root, filepath.Join(root, "nm"))
	if got := extendsLines(nm); len(got) != 1 || !strings.HasPrefix(got[0], "extends:node_modules/@tsconfig/node20/tsconfig.json\x00") ||
		strings.HasSuffix(got[0], outsideRepository) {
		t.Errorf("nm extends lines %q, want the node_modules config hashed", got)
	}
}

func TestTsconfigExtendsThroughALinkOutsideIsNotRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	outer := t.TempDir()
	root := filepath.Join(outer, "repo")
	writeFiles(t, outer, map[string]string{
		"secret.json":        `{"compilerOptions":{"strict":true}}`,
		"repo/tsconfig.json": `{"extends": "./base.json"}`,
	})
	if err := os.Symlink(filepath.Join(outer, "secret.json"), filepath.Join(root, "base.json")); err != nil {
		t.Fatal(err)
	}
	configs, _ := buildInputLines(root, root)
	got := extendsLines(configs)
	if len(got) != 1 || got[0] != "extends:base.json\x00"+outsideRepository {
		t.Errorf("extends lines %q, want the link cut with the marker", got)
	}
	digest := buildInputsDigest(root, root)
	if err := os.WriteFile(filepath.Join(outer, "secret.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if buildInputsDigest(root, root) != digest {
		t.Error("the build-inputs digest read a file outside the repository through a link")
	}
}
