package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func withPackBuild(t *testing.T, version, digests, base string) {
	t.Helper()
	ov, od, ob := packVersion, packDigests, packBaseURL
	packVersion, packDigests, packBaseURL = version, digests, base
	t.Cleanup(func() { packVersion, packDigests, packBaseURL = ov, od, ob })
}

func TestPackFileName(t *testing.T) {
	if got := PackFileName("v1.1.0", "linux-musl/amd64"); got != "graphlume-toolchains_v1.1.0_linux-musl_amd64.tar.gz" {
		t.Fatal(got)
	}
}

func TestInstallPackDownloadsTheRecordedPack(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	pack := packWith(t, hostPlatform(), nil)
	b, err := os.ReadFile(pack) //nolint:gosec // test file
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "v9.9.9"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "v9.9.9", PackFileName("v9.9.9", hostPlatform())), b, 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer srv.Close()
	prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}

	withPackBuild(t, "v9.9.9", "plan9/386="+hex.EncodeToString(sum[:])+","+hostPlatform()+"="+hex.EncodeToString(sum[:]), srv.URL+"/")
	if !PackAvailable() {
		t.Fatal("PackAvailable = false with a digest for this platform")
	}
	if _, err := prov.InstallPack(context.Background(), nil); err != nil {
		t.Fatalf("InstallPack: %v", err)
	}

	withPackBuild(t, "v9.9.9", hostPlatform()+"="+hex.EncodeToString(make([]byte, 32)), srv.URL+"/")
	if _, err := prov.InstallPack(context.Background(), nil); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("a pack with another digest: %v", err)
	}
}

func TestInstallPackWithoutARecordedPack(t *testing.T) {
	withPackBuild(t, "", "", "http://127.0.0.1:1/")
	prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	if _, err := prov.InstallPack(context.Background(), nil); !errors.Is(err, ErrNoPack) || PackAvailable() {
		t.Fatalf("a dev build: %v", err)
	}
	withPackBuild(t, "v9.9.9", "plan9/386="+hex.EncodeToString(make([]byte, 32)), "http://127.0.0.1:1/")
	if _, err := prov.InstallPack(context.Background(), nil); !errors.Is(err, ErrNoPack) {
		t.Fatalf("no digest for this platform: %v", err)
	}
}

// Under provision: never the pack is not even downloaded.
func TestInstallPackUnderNeverDownloadsNothing(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		http.NotFound(w, nil)
	}))
	defer srv.Close()
	withPackBuild(t, "v9.9.9", hostPlatform()+"="+hex.EncodeToString(make([]byte, 32)), srv.URL+"/")
	prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionNever, Audit: &MemoryAudit{}}
	if _, err := prov.InstallPack(context.Background(), nil); !errors.Is(err, ErrProvisionNotPermitted) {
		t.Fatalf("err = %v, want ErrProvisionNotPermitted", err)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("%d request(s) for a pack that may not be installed", n)
	}
}
