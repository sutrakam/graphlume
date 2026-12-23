package cli

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

// fakeRelease is a loopback release host: /<repo>/releases/latest redirects
// to the tag, and /<repo>/releases/download/<tag>/ serves SHA256SUMS and the
// archive for this platform, holding binary at its root.
type fakeRelease struct {
	srv  *httptest.Server
	hits atomic.Int64
}

func newFakeRelease(t *testing.T, tag string, binary []byte, sumsFor func(name string, archive []byte) string) *fakeRelease {
	t.Helper()
	name, archive := releaseArchiveFor(t, tag, binary)
	sums := sumsFor(name, archive)
	f := &fakeRelease{}
	prefix := "/" + upgradeRepo + "/releases/"
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		switch r.URL.Path {
		case prefix + "latest":
			http.Redirect(w, r, prefix+"tag/"+tag, http.StatusFound)
		case prefix + "tag/" + tag:
			w.WriteHeader(http.StatusOK)
		case prefix + "download/" + tag + "/SHA256SUMS":
			_, _ = w.Write([]byte(sums))
		case prefix + "download/" + tag + "/" + name:
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// releaseArchiveFor builds the archive a release publishes for this
// platform: a zip on Windows, a .tar.gz elsewhere (the .tar.xz fallback).
func releaseArchiveFor(t *testing.T, tag string, binary []byte) (string, []byte) {
	t.Helper()
	var buf bytes.Buffer
	if runtime.GOOS == "windows" {
		zw := zip.NewWriter(&buf)
		w, err := zw.Create("graphlume.exe")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(binary)
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("graphlume_%s_windows_%s.zip", tag, runtime.GOARCH), buf.Bytes()
	}
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct {
		name string
		body []byte
	}{{"LICENSE", []byte("license")}, {"graphlume", binary}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o755, Size: int64(len(f.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write(f.body)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("graphlume_%s_%s_%s.tar.gz", tag, runtime.GOOS, runtime.GOARCH), buf.Bytes()
}

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// setUpgradeSeams points the upgrade at host, at a binary at exe holding
// "old", and at a signature check that has no verifier; it returns exe.
func setUpgradeSeams(t *testing.T, host, exe string) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("GRAPHLUME_OFFLINE", "")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldHost, oldExe, oldSig, oldVersion := releaseHost, upgradeExecutable, signatureCheck, Version
	releaseHost = host
	upgradeExecutable = func() (string, error) { return exe, nil }
	signatureCheck = func(context.Context, string, string, string) (string, bool, error) {
		return "not checked: no signature verifier in this test", false, nil
	}
	Version = "v1.1.0"
	t.Cleanup(func() {
		releaseHost, upgradeExecutable, signatureCheck, Version = oldHost, oldExe, oldSig, oldVersion
	})
	return exe
}

func binName() string {
	if runtime.GOOS == "windows" {
		return "graphlume.exe"
	}
	return "graphlume"
}

// TestUpgradeDefersToPackageManager: a binary a package manager installed is
// the manager's to replace. upgrade prints the manager's command, sends no
// request and leaves the binary alone.
func TestUpgradeDefersToPackageManager(t *testing.T) {
	rel := newFakeRelease(t, "v9.9.9", []byte("new"), func(name string, a []byte) string {
		return sha256Hex(a) + "  " + name + "\n"
	})
	exe := setUpgradeSeams(t, rel.srv.URL, filepath.Join(t.TempDir(), "opt", "homebrew", "Cellar", "graphlume", "1.1.0", "bin", binName()))

	out, err := runRoot(t, "upgrade", "--project", t.TempDir())
	if err != nil {
		t.Fatalf("upgrade: %v\n%s", err, out)
	}
	if !strings.Contains(out, "brew upgrade graphlume") {
		t.Errorf("upgrade on a Homebrew install should name 'brew upgrade graphlume':\n%s", out)
	}
	if n := rel.hits.Load(); n != 0 {
		t.Errorf("upgrade on a Homebrew install sent %d requests, want none", n)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Errorf("the Homebrew binary was overwritten: %q", b)
	}

	out, err = runRoot(t, "version", "--check", "--project", t.TempDir())
	if err != nil {
		t.Fatalf("version --check: %v\n%s", err, out)
	}
	if !strings.Contains(out, "v9.9.9") || !strings.Contains(out, "brew upgrade graphlume") {
		t.Errorf("version --check on a Homebrew install should name the release and the manager's command:\n%s", out)
	}
}

// TestUpgradeVerifiesDigest: the archive must match its line in SHA256SUMS.
// A mismatch stops the upgrade with the binary untouched; a match replaces
// the binary with the one in the archive.
func TestUpgradeVerifiesDigest(t *testing.T) {
	t.Run("mismatch", func(t *testing.T) {
		rel := newFakeRelease(t, "v9.9.9", []byte("new"), func(name string, _ []byte) string {
			return sha256Hex([]byte("something else")) + "  " + name + "\n"
		})
		exe := setUpgradeSeams(t, rel.srv.URL, filepath.Join(t.TempDir(), "bin", binName()))
		out, err := runRoot(t, "upgrade", "--project", t.TempDir())
		if err == nil || !strings.Contains(err.Error(), "SHA-256") {
			t.Fatalf("upgrade with a wrong digest: err = %v, want a SHA-256 mismatch\n%s", err, out)
		}
		if b, _ := os.ReadFile(exe); string(b) != "old" {
			t.Errorf("a failed upgrade changed the binary: %q", b)
		}
		left, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), ".graphlume-upgrade-*"))
		if len(left) != 0 {
			t.Errorf("a failed upgrade left staged files: %v", left)
		}
	})
	t.Run("match", func(t *testing.T) {
		rel := newFakeRelease(t, "v9.9.9", []byte("new"), func(name string, a []byte) string {
			return sha256Hex([]byte("x")) + "  graphlume_v9.9.9_plan9_mips.tar.xz\n" + sha256Hex(a) + "  " + name + "\n"
		})
		exe := setUpgradeSeams(t, rel.srv.URL, filepath.Join(t.TempDir(), "bin", binName()))
		out, err := runRoot(t, "upgrade", "--project", t.TempDir())
		if err != nil {
			t.Fatalf("upgrade: %v\n%s", err, out)
		}
		if b, _ := os.ReadFile(exe); string(b) != "new" {
			t.Errorf("the binary was not replaced: %q\n%s", b, out)
		}
		if !strings.Contains(out, "v9.9.9") {
			t.Errorf("upgrade should name the version it installed:\n%s", out)
		}
		out, err = runRoot(t, "upgrade", "--project", t.TempDir())
		if err != nil {
			t.Fatalf("second upgrade: %v\n%s", err, out)
		}
	})
}

// TestVersionCheckOffline: under GRAPHLUME_OFFLINE=1, version --check says
// the check was skipped and why, and upgrade refuses; neither sends a request.
func TestVersionCheckOffline(t *testing.T) {
	rel := newFakeRelease(t, "v9.9.9", []byte("new"), func(name string, a []byte) string {
		return sha256Hex(a) + "  " + name + "\n"
	})
	exe := setUpgradeSeams(t, rel.srv.URL, filepath.Join(t.TempDir(), "bin", binName()))
	// The release host is loopback, which GRAPHLUME_OFFLINE permits for an
	// offline bundle; the real host is not, so the test refuses by the
	// variable before any request, whatever the host.
	t.Setenv("GRAPHLUME_OFFLINE", "1")

	out, err := runRoot(t, "version", "--check", "--project", t.TempDir())
	if err != nil {
		t.Fatalf("version --check offline: %v\n%s", err, out)
	}
	if !strings.Contains(out, "GRAPHLUME_OFFLINE") {
		t.Errorf("version --check offline should say GRAPHLUME_OFFLINE skipped the check:\n%s", out)
	}
	_, err = runRoot(t, "upgrade", "--project", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "GRAPHLUME_OFFLINE") {
		t.Errorf("upgrade offline: err = %v, want a refusal naming GRAPHLUME_OFFLINE", err)
	}
	if n := rel.hits.Load(); n != 0 {
		t.Errorf("offline, %d requests were sent, want none", n)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Errorf("an offline upgrade changed the binary: %q", b)
	}
}

// TestUpgradeSwapOnWindowsRenamesOld: Windows cannot replace a running
// executable, but it can rename it. The swap moves the old binary aside as
// <name>.old and the new one into its place.
func TestUpgradeSwapOnWindowsRenamesOld(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "graphlume.exe")
	staged := filepath.Join(dir, ".graphlume-upgrade-1")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staged, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := swapBinary(exe, staged, "windows"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "new" {
		t.Errorf("exe = %q, want new", b)
	}
	if b, _ := os.ReadFile(exe + ".old"); string(b) != "old" {
		t.Errorf("exe.old = %q, want old", b)
	}
}
