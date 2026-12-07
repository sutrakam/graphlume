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
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func nodeTarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		_ = tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(body))})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func servedNodePin(t *testing.T, body []byte) nodePin {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	t.Cleanup(srv.Close)
	sum := sha256.Sum256(body)
	return nodePin{Version: "24.22.3", URL: srv.URL + "/node.tar.gz", SHA256: hex.EncodeToString(sum[:])}
}

// M1: an archive without the node binary is not an install: nothing is put
// in place and the call fails.
func TestManagedNodeInstallRefusesAnArchiveWithoutNode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tar.gz layout")
	}
	t.Setenv(ToolchainDirEnv, t.TempDir())
	np := servedNodePin(t, nodeTarball(t, map[string]string{"node-v24.22.3-x/README.md": "no binary here"}))
	p := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}, ManagedNode: true}
	if _, err := p.installManagedNode(context.Background(), np); err == nil {
		t.Fatal("an archive without bin/node installed")
	}
	if _, err := os.Stat(ToolchainDir(Indexer("node"), "24.22.3")); !os.IsNotExist(err) {
		t.Fatalf("a toolchain directory was left: %v", err)
	}
	if len(stalePartials()) != 0 {
		t.Fatalf("staging left behind: %v", stalePartials())
	}
}

// M1: installs of the same Node running at once each succeed and leave one
// complete copy, with no staging directory behind.
func TestManagedNodeConcurrentInstalls(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tar.gz layout")
	}
	t.Setenv(ToolchainDirEnv, t.TempDir())
	np := servedNodePin(t, nodeTarball(t, map[string]string{"node-v24.22.3-x/bin/node": "#!/bin/sh\necho v24.22.3\n", "node-v24.22.3-x/LICENSE": "MIT"}))
	var wg sync.WaitGroup
	errc := make(chan error, 6)
	for range 6 {
		wg.Go(func() {
			p := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}, ManagedNode: true}
			_, err := p.installManagedNode(context.Background(), np)
			errc <- err
		})
	}
	wg.Wait()
	close(errc)
	for err := range errc {
		if err != nil {
			t.Errorf("install: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(ToolchainDir(Indexer("node"), "24.22.3"), "bin", "node")); err != nil {
		t.Fatalf("no node after concurrent installs: %v", err)
	}
	if left := stalePartials(); len(left) != 0 {
		t.Fatalf("staging left behind: %v", left)
	}
}

// M1: native npm installs of the same pin running at once all succeed.
func TestNativeInstallConcurrent(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	reg := newFakeRegistry(t)
	top := NPMPackage{Name: "tool", Version: "1.0.0", License: "MIT"}
	topBytes := reg.add(&top, map[string]string{"package.json": `{"name":"tool"}`, "main.js": "1"})
	m := NPMManifest{Top: top, Entry: "main.js"}
	sum := sha256.Sum256(topBytes)
	pin := Pin{Indexer: "tool", Version: "1.0.0", Binary: "tool", Channel: ChannelNPM, NPMPackage: "tool", TarballSHA256: hex.EncodeToString(sum[:])}
	var wg sync.WaitGroup
	errc := make(chan error, 6)
	for range 6 {
		wg.Go(func() {
			p := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
			_, err := p.nativeInstallManifest(context.Background(), pin, m, reg.url)
			errc <- err
		})
	}
	wg.Wait()
	close(errc)
	for err := range errc {
		if err != nil {
			t.Errorf("install: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(ToolchainDir("tool", "1.0.0"), npmInstalledMarker)); err != nil {
		t.Fatalf("no complete install: %v", err)
	}
	if left := stalePartials(); len(left) != 0 {
		t.Fatalf("staging left behind: %v", left)
	}
}

// M1: the directory replaceDir moves an old install aside into is cleaned up
// by indexers fix like an interrupted install.
func TestStalePartialsIncludesMovedAsideInstalls(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	old := filepath.Join(ToolchainsDir(), "scip-ruby@1.0.0.old-123")
	if err := os.MkdirAll(old, 0o750); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(stalePartials(), func(s string) bool { return strings.HasSuffix(s, ".old-123") }) {
		t.Fatalf("stalePartials() = %v", stalePartials())
	}
}
