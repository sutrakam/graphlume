package cli

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

func TestShippedToolchainsCheck(t *testing.T) {
	if c := shippedToolchainsCheck(t.TempDir()); c.Status != "warn" || !strings.Contains(c.Detail, "no full-edition toolchains") {
		t.Fatalf("no marker: %+v", c)
	}
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"tool@1/bin/tool": "abc"})
	if err := indexer.WriteShippedManifest(root, indexer.HostPlatform()); err != nil {
		t.Fatal(err)
	}
	if c := shippedToolchainsCheck(root); c.Status != "ok" || !strings.Contains(c.Detail, "1 file") {
		t.Fatalf("intact: %+v", c)
	}
	writeFiles(t, root, map[string]string{"tool@1/bin/tool": "abd"})
	c := shippedToolchainsCheck(root)
	if c.Status != "fail" || len(c.Examples) != 1 || c.Examples[0] != "tool@1/bin/tool" || c.Remedy == "" {
		t.Fatalf("changed: %+v", c)
	}
}

func TestIndexersStageRefusesSomethingThatIsNotAPack(t *testing.T) {
	root := isolate(t)
	p := filepath.Join(t.TempDir(), "x.tar.gz")
	f, err := os.Create(p) //nolint:gosec // test file
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	_ = tar.NewWriter(gz).Close()
	_ = gz.Close()
	_ = f.Close()
	_, err = run(t, root, "indexers", "stage", "--from", p, "--into", filepath.Join(t.TempDir(), "tc"))
	if err == nil || !strings.Contains(err.Error(), "not a GraphLume toolchain pack") {
		t.Fatalf("err = %v", err)
	}
}
