package indexer

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func TestParseNodeMajor(t *testing.T) {
	for in, want := range map[string]int{"v24.22.3": 24, "v18.0.0\n": 18, "26.14.0": 26} {
		if got, ok := ParseNodeMajor(in); !ok || got != want {
			t.Errorf("ParseNodeMajor(%q) = %d,%v want %d", in, got, ok, want)
		}
	}
	if _, ok := ParseNodeMajor("node: command not found"); ok {
		t.Error("garbage parsed")
	}
}

func TestNodePreflight(t *testing.T) {
	cases := []struct {
		banner          string
		blocked, advise bool
	}{
		{"v16.20.2", true, false},
		{"v18.20.0", false, true},
		{"v20.20.2", false, false},
		{"v24.22.3", false, false},
		{"v27.0.0", false, true},
		{"", false, false}, // probe skipped: say nothing
	}
	for _, c := range cases {
		block, adv := nodePreflight(c.banner)
		if (block != "") != c.blocked || (adv != "") != c.advise {
			t.Errorf("%q: block=%q advisory=%q", c.banner, block, adv)
		}
	}
}

func TestPlanStepBlocksAnOldNode(t *testing.T) {
	plan := &Plan{Runner: RunnerNative, Toolchain: Toolchain{Tools: map[Tool]ToolStatus{
		ToolNode: {Tool: ToolNode, Present: true, Version: "v16.20.2"},
	}}}
	step := Step{Project: Project{Language: LangTypeScript}}
	applyNodePreflight(plan, &step)
	if !step.Blocked || step.Reason == "" {
		t.Fatalf("step = %+v", step)
	}
}

func TestNodePinsCoverEveryReleasedPlatform(t *testing.T) {
	want := []string{"darwin/arm64", "darwin/amd64", "linux/arm64", "linux/amd64", "windows/arm64", "windows/amd64"}
	for _, k := range want {
		np, ok := managedNodePins[k]
		if !ok || len(np.SHA256) != 64 || !strings.HasPrefix(np.URL, "https://nodejs.org/dist/v"+ManagedNodeVersion+"/") {
			t.Errorf("%s: %+v", k, np)
		}
	}
}

func TestManagedNodeInstallKeepsOnlyTheBinaryAndLicence(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tar.gz layout")
	}
	t.Setenv(ToolchainDirEnv, t.TempDir())
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range map[string]string{
		"node-v24.22.3-x/bin/node": "#!/bin/sh\necho v24.22.3\n", "node-v24.22.3-x/LICENSE": "MIT",
		"node-v24.22.3-x/include/node/node.h": "h", "node-v24.22.3-x/lib/node_modules/npm/index.js": "npm",
	} {
		_ = tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(body))})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()
	body := buf.Bytes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer srv.Close()
	sum := sha256.Sum256(body)
	np := nodePin{Version: "24.22.3", URL: srv.URL + "/node.tar.gz", SHA256: hex.EncodeToString(sum[:]), Zip: false}

	p := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}, ManagedNode: true}
	bin, err := p.installManagedNode(context.Background(), np)
	if err != nil {
		t.Fatalf("installManagedNode: %v", err)
	}
	dir := ToolchainDir(Indexer("node"), "24.22.3")
	if bin != filepath.Join(dir, "bin") {
		t.Fatalf("bin = %q", bin)
	}
	for _, f := range []string{"bin/node", "LICENSE"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	for _, f := range []string{"include", "lib"} {
		if _, err := os.Stat(filepath.Join(dir, f)); !os.IsNotExist(err) {
			t.Errorf("%s was extracted", f)
		}
	}
}

func TestManagedNodeIsOffUnlessConfigured(t *testing.T) {
	p := &Provisioner{Policy: config.ProvisionAuto}
	if _, err := p.EnsureManagedNode(context.Background()); err == nil {
		t.Fatal("managed Node installed without managed_node: true")
	}
}
