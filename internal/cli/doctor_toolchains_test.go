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

func TestOfflineCheck(t *testing.T) {
	c := offlineCheck(nil, "linux/amd64", "/opt/share/graphlume/toolchains")
	if c.Name != "offline proof" || c.Status != "ok" || !strings.HasPrefix(c.Detail, "yes") || !strings.Contains(c.Detail, "/opt/share/graphlume/toolchains") {
		t.Fatalf("ready: %+v", c)
	}
	gaps := []indexer.SetupItem{{Language: "Python", Missing: "scip-python", Manual: "graphlume indexers install"},
		{Language: "Go", Missing: "Go module dependencies (empty or incomplete module cache)", Manual: "go mod download"}}
	c = offlineCheck(gaps, "linux/amd64", "")
	if c.Status != "warn" || !strings.HasPrefix(c.Detail, "no: 2 things are missing") || len(c.Examples) != 2 ||
		c.Examples[0] != "Python: scip-python (graphlume indexers install)" ||
		!strings.Contains(c.Remedy, "graphlume indexers bundle --platform linux/amd64") || !strings.Contains(c.Remedy, "install.sh --full") {
		t.Fatalf("gaps: %+v", c)
	}
}

func TestDoctorOfflineOnARepositoryWithNothingToProve(t *testing.T) {
	root := isolate(t)
	out, err := run(t, root, "doctor", "--offline")
	if err != nil || !strings.Contains(out, "offline proof") || !strings.Contains(out, "yes") {
		t.Fatalf("err %v:\n%s", err, out)
	}
}
