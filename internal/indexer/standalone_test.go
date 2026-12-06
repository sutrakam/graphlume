package indexer

import (
	"archive/tar"
	"archive/zip"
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
)

const raExe = "#!/bin/sh\necho rust-analyzer\n"

func serveRelease(t *testing.T, body []byte) (url, sum string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	t.Cleanup(srv.Close)
	s := sha256.Sum256(body)
	return srv.URL + "/asset", hex.EncodeToString(s[:])
}

func gzBytes(body string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	_, _ = gz.Write([]byte(body))
	_ = gz.Close()
	return buf.Bytes()
}

func tarGzBytes(files map[string]string) []byte {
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

func zipBytes(files map[string]string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, _ := zw.Create(name) // mode 0: no exec bit, as Windows zips are
		_, _ = w.Write([]byte(body))
	}
	_ = zw.Close()
	return buf.Bytes()
}

func archivedPin(kind ReleaseArchive, entry, url, sum string) Pin {
	return Pin{Indexer: SCIPRustAnalyzer, Language: LangRust, Version: "2026-11-16", Binary: "rust-analyzer",
		Channel: ChannelStandaloneRelease, ReleaseURL: url, ReleaseSHA256: sum, ReleaseArchive: kind, ReleaseEntry: entry}
}

func TestStandaloneInstallUnpacksEachArchiveKind(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("exec bit")
	}
	for _, tc := range []struct {
		name  string
		kind  ReleaseArchive
		entry string
		body  []byte
	}{
		{"gz", ArchiveGz, "", gzBytes(raExe)},
		{"tar.gz", ArchiveTarGz, "ra-x/rust-analyzer", tarGzBytes(map[string]string{"ra-x/rust-analyzer": raExe, "ra-x/README": "r"})},
		{"zip", ArchiveZip, "rust-analyzer", zipBytes(map[string]string{"rust-analyzer": raExe, "rust-analyzer.pdb": "pdb"})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(ToolchainDirEnv, t.TempDir())
			t.Setenv("HOME", t.TempDir())
			url, sum := serveRelease(t, tc.body)
			p := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
			inst, err := p.standaloneInstall(context.Background(), archivedPin(tc.kind, tc.entry, url, sum))
			if err != nil {
				t.Fatalf("standaloneInstall: %v", err)
			}
			bin := filepath.Join(ToolchainDir(SCIPRustAnalyzer, "2026-11-16"), "bin")
			if inst.Path != filepath.Join(bin, "rust-analyzer") || inst.Version != "2026-11-16" {
				t.Fatalf("installed = %+v", inst)
			}
			if b, _ := os.ReadFile(inst.Path); string(b) != raExe {
				t.Errorf("content = %q", b)
			}
			if fi, _ := os.Stat(inst.Path); fi.Mode()&0o111 == 0 {
				t.Errorf("mode = %v, want executable", fi.Mode())
			}
			if ents, _ := os.ReadDir(bin); len(ents) != 1 {
				t.Errorf("bin holds %d entries, want only the binary", len(ents))
			}
		})
	}
}

func TestStandaloneInstallChecksTheArchiveDigestBeforeUnpacking(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	t.Setenv("HOME", t.TempDir())
	url, _ := serveRelease(t, gzBytes(raExe))
	p := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	_, err := p.standaloneInstall(context.Background(), archivedPin(ArchiveGz, "", url, strings.Repeat("0", 64)))
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("err = %v, want ErrChecksumMismatch", err)
	}
	dir := ToolchainDir(SCIPRustAnalyzer, "2026-11-16")
	for _, d := range []string{dir, dir + ".partial"} {
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Errorf("an unverified archive left %s: %v", d, err)
		}
	}
}

func TestStandaloneInstallRefusesAnArchiveWithoutTheEntry(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	t.Setenv("HOME", t.TempDir())
	url, sum := serveRelease(t, tarGzBytes(map[string]string{"ra-x/README": "r"}))
	p := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	_, err := p.standaloneInstall(context.Background(), archivedPin(ArchiveTarGz, "ra-x/rust-analyzer", url, sum))
	if err == nil || !strings.Contains(err.Error(), "ra-x/rust-analyzer") {
		t.Fatalf("err = %v, want it to name the missing entry", err)
	}
	dir := ToolchainDir(SCIPRustAnalyzer, "2026-11-16")
	for _, d := range []string{dir, dir + ".partial"} {
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Errorf("a failed install left %s: %v", d, err)
		}
	}
}

func TestLegacyBinaryIsNotMigratedForAnArchivedPin(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(ToolchainDirEnv, t.TempDir())
	legacy := filepath.Join(home, ".graphlume", "bin")
	_ = os.MkdirAll(legacy, 0o750)
	_ = os.WriteFile(filepath.Join(legacy, "rust-analyzer"), []byte(raExe), 0o755)
	// A digest equal to the raw binary's: for an archived pin it names the
	// archive, so a match is a coincidence to ignore, not a proof.
	pin := archivedPin(ArchiveGz, "", "https://invalid.example/never", sha256Of(raExe))
	if moved, _ := migrateLegacyBinary(pin); moved {
		t.Fatal("a raw binary was migrated on an archive's digest")
	}
	if legacyCopyMatches(pin) {
		t.Fatal("fix lists a migration it would not make")
	}
}
