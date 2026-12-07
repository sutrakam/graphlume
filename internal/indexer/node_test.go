package indexer

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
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

// G7: managed_node: true chooses GraphLume's Node; downloading it still
// needs a yes, and a terminal is not one.
func TestManagedNodeIsNotDownloadedWithoutConsent(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	t.Setenv(download.OfflineEnv, "")
	if !ManagedNodeAvailable() {
		t.Skip("no managed Node for this platform")
	}
	off := &Provisioner{Policy: config.ProvisionAuto}
	if _, err := off.EnsureManagedNode(context.Background()); !errors.Is(err, ErrManagedNodeOff) {
		t.Fatalf("managed_node off: err = %v", err)
	}
	p := &Provisioner{Policy: config.ProvisionPrompt, ManagedNode: true, Audit: &MemoryAudit{}}
	if _, err := p.EnsureManagedNode(context.Background()); !errors.Is(err, ErrProvisionNeedsConsent) {
		t.Fatalf("no prompter: err = %v, want ErrProvisionNeedsConsent", err)
	}
	var asked []string
	p.Prompt = func(_ context.Context, r ProvisionRequest) (bool, error) {
		asked = append(asked, r.Ref)
		return false, nil
	}
	if _, err := p.EnsureManagedNode(context.Background()); !errors.Is(err, ErrProvisionDeclined) {
		t.Fatalf("declined: err = %v", err)
	}
	if len(asked) != 1 || asked[0] != "node@"+ManagedNodeVersion {
		t.Fatalf("asked %v", asked)
	}
}

// A yes proceeds to the download, which the test guard then refuses: the
// proof that consent, not the flag, opened the way.
func TestManagedNodeProceedsOnAYes(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	t.Setenv(download.OfflineEnv, "")
	t.Setenv(download.TestNetworkEnv, "")
	if !ManagedNodeAvailable() {
		t.Skip("no managed Node for this platform")
	}
	p := &Provisioner{Policy: config.ProvisionPrompt, ManagedNode: true, Audit: &MemoryAudit{},
		Prompt: func(context.Context, ProvisionRequest) (bool, error) { return true, nil }}
	if _, err := p.EnsureManagedNode(context.Background()); !errors.Is(err, download.ErrNetworkInTest) {
		t.Fatalf("err = %v, want the download attempted", err)
	}
}

func TestManagedNodeOfflineAsksNobodyAndSaysWhy(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	t.Setenv(download.OfflineEnv, "1")
	if !ManagedNodeAvailable() {
		t.Skip("no managed Node for this platform")
	}
	asked := false
	p := &Provisioner{Policy: config.ProvisionPrompt, ManagedNode: true, Audit: &MemoryAudit{},
		Prompt: func(context.Context, ProvisionRequest) (bool, error) { asked = true; return true, nil }}
	_, err := p.EnsureManagedNode(context.Background())
	if !errors.Is(err, download.ErrOffline) || !strings.Contains(err.Error(), "GRAPHLUME_OFFLINE") {
		t.Fatalf("err = %v", err)
	}
	if asked {
		t.Fatal("asked for a download that cannot happen")
	}
}

func TestMuslHostIsNotOfferedManagedNode(t *testing.T) {
	saved := muslHost
	t.Cleanup(func() { muslHost = saved })
	muslHost = func() bool { return true }
	if ManagedNodeAvailable() || len(nodePinsForHost()) != 0 {
		t.Fatal("a glibc Node offered on musl")
	}
	p := &Provisioner{Policy: config.ProvisionAuto, ManagedNode: true}
	t.Setenv(ToolchainDirEnv, t.TempDir())
	if _, err := p.EnsureManagedNode(context.Background()); err == nil || !strings.Contains(err.Error(), "musl") {
		t.Fatalf("err = %v, want the musl reason", err)
	}
}

// The probe finds the managed Node in GraphLume's toolchain directory even
// when it is not on PATH. The indexers that need it are scripts that run
// `exec node`, so its directory must go on their PATH, with managed_node on
// or off: otherwise they exit 127, "node: not found".
func TestPlanPutsAManagedNodeFoundByTheProbeOnPATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stands in for node")
	}
	t.Setenv(ToolchainDirEnv, t.TempDir())
	t.Setenv("PATH", t.TempDir())
	bin := filepath.Join(ToolchainDir(Indexer("node"), ManagedNodeVersion), "bin")
	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "node"), []byte("#!/bin/sh\necho v"+ManagedNodeVersion+"\n"), 0o755); err != nil { //nolint:gosec // test stand-in executable
		t.Fatal(err)
	}
	if ManagedNodeBin() != bin {
		t.Skip("no managed Node for this platform")
	}
	repo := t.TempDir()
	for name, body := range map[string]string{"package.json": `{"name":"x"}`, "tsconfig.json": `{}`, "a.ts": "export const a = 1\n"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, on := range []bool{true, false} {
		cfg := config.Defaults()
		cfg.IndexerManagedNode = on
		plan, err := NewPlan(context.Background(), repo, cfg)
		if err != nil {
			t.Fatal(err)
		}
		if plan.ManagedNodeBin != bin {
			t.Errorf("managed_node %v: ManagedNodeBin = %q, want %q (node probed at %q)", on, plan.ManagedNodeBin, bin, plan.Toolchain.Tools[ToolNode].Path)
		}
	}
}

// M6: a musl Linux with a glibc compatibility layer (Alpine's libc6-compat or
// gcompat) is still musl, as install.sh says: its ld-linux loader leads to
// the musl loader or to gcompat. A real glibc loader beside musl's is glibc.
func TestDetectMuslSeesThroughACompatibilityLoader(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	layout := func(t *testing.T, link string) string {
		root := t.TempDir()
		for _, d := range []string{"lib", "lib64"} {
			if err := os.MkdirAll(filepath.Join(root, d), 0o750); err != nil {
				t.Fatal(err)
			}
		}
		musl := filepath.Join(root, "lib", "ld-musl-x86_64.so.1")
		if err := os.WriteFile(musl, []byte("musl"), 0o600); err != nil {
			t.Fatal(err)
		}
		ld := filepath.Join(root, "lib64", "ld-linux-x86-64.so.2")
		switch link {
		case "musl":
			if err := os.Symlink(musl, ld); err != nil {
				t.Fatal(err)
			}
		case "gcompat":
			gc := filepath.Join(root, "lib", "libgcompat.so.0")
			if err := os.WriteFile(gc, []byte("gcompat"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(gc, ld); err != nil {
				t.Fatal(err)
			}
		case "glibc":
			if err := os.WriteFile(ld, []byte("glibc"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return root
	}
	for link, want := range map[string]bool{"none": true, "musl": true, "gcompat": true, "glibc": false} {
		if got := detectMuslAt(layout(t, link)); got != want {
			t.Errorf("%s: detectMusl = %v, want %v", link, got, want)
		}
	}
}
