package cli

import (
	"encoding/xml"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func releaseScript(t *testing.T, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts")
	}
	p, err := filepath.Abs(filepath.Join("..", "..", "scripts", "release", name))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("scripts/release/%s is missing", name)
	}
	return p
}

func TestPackageScriptsParse(t *testing.T) {
	for _, s := range []string{"build-apt-repo.sh", "build-yum-repo.sh", "render-choco.sh", "test-packages.sh"} {
		if out, err := exec.Command("sh", "-n", releaseScript(t, s)).CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", s, err, out)
		}
	}
}

func TestRepoScriptsRefuseWithoutSigningKey(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "graphlume_1.1.0-1_amd64.deb"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]string{
		"build-apt-repo.sh": {dir, filepath.Join(dir, "out")},
		"build-yum-repo.sh": {dir, filepath.Join(dir, "out"), "https://example.invalid/yum"},
	} {
		cmd := exec.Command("sh", append([]string{releaseScript(t, name)}, args...)...)
		cmd.Env = append(os.Environ(), "GPG_KEY_ID=")
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "GPG_KEY_ID") {
			t.Errorf("%s ran without a signing key: err=%v out=%s", name, err, out)
		}
		if _, statErr := os.Stat(filepath.Join(dir, "out")); statErr == nil {
			t.Errorf("%s wrote output without a signing key", name)
		}
	}
}

func TestRenderChocoWritesNuspecAndChecksum(t *testing.T) {
	dir := t.TempDir()
	sums := filepath.Join(dir, "SHA256SUMS")
	sha := strings.Repeat("ab", 32)
	if err := os.WriteFile(sums, []byte(sha+"  graphlume_v1.1.0_windows_amd64.zip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "choco")
	if b, err := exec.Command("sh", releaseScript(t, "render-choco.sh"), "v1.1.0", sums, out).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	data, err := os.ReadFile(filepath.Join(out, "graphlume.nuspec"))
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct {
		Metadata struct {
			ID      string `xml:"id"`
			Version string `xml:"version"`
		} `xml:"metadata"`
	}
	if err := xml.Unmarshal(data, &pkg); err != nil {
		t.Fatalf("nuspec is not valid XML: %v", err)
	}
	if pkg.Metadata.ID != "graphlume" || pkg.Metadata.Version != "1.1.0" {
		t.Errorf("nuspec id/version = %q/%q", pkg.Metadata.ID, pkg.Metadata.Version)
	}
	ps, err := os.ReadFile(filepath.Join(out, "tools", "chocolateyinstall.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ps), sha) || !strings.Contains(string(ps), "v1.1.0/graphlume_v1.1.0_windows_amd64.zip") || regexp.MustCompile(`@[A-Z0-9_]+@`).Match(ps) {
		t.Errorf("install script not fully rendered:\n%s", ps)
	}
	// A release with no windows checksum is refused.
	if err := os.WriteFile(sums, []byte(sha+"  other.zip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command("sh", releaseScript(t, "render-choco.sh"), "v1.1.0", sums, filepath.Join(dir, "c2")).CombinedOutput(); err == nil {
		t.Errorf("render-choco accepted a missing checksum: %s", b)
	}
}
