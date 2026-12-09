package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// releaseSums writes a SHA256SUMS for tag with the archives the release
// builds: .tar.xz for macOS and Linux, .zip for Windows, and the toolchain
// packs (.tar.gz).
func releaseSums(t *testing.T, tag string) string {
	t.Helper()
	var b strings.Builder
	for i, n := range []string{
		"graphlume_" + tag + "_darwin_arm64.tar.xz", "graphlume_" + tag + "_darwin_amd64.tar.xz",
		"graphlume_" + tag + "_linux_arm64.tar.xz", "graphlume_" + tag + "_linux_amd64.tar.xz",
		"graphlume_" + tag + "_windows_amd64.zip",
		"graphlume-toolchains_" + tag + "_linux_amd64.tar.gz",
		"graphlume_" + tag + "_windows_arm64.zip",
	} {
		b.WriteString(strings.Repeat(string("abcdef7"[i]), 64) + "  " + n + "\n")
	}
	p := filepath.Join(t.TempDir(), "SHA256SUMS")
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// GraphLume ships one edition. The full edition's archives, formula, Scoop
// manifest and winget package are gone from the release and from the
// scripts that render the channels; the offline pack (install.sh --full) and
// the full container image are what remain of it.
func TestOnlyOneEditionIsDistributed(t *testing.T) {
	parallelTest(t)
	for _, gone := range []string{
		"packaging/homebrew/graphlume-full.rb",
		"packaging/scoop/graphlume-full.json",
		"packaging/winget-full",
	} {
		if _, err := os.Stat(filepath.Join("..", "..", filepath.FromSlash(gone))); err == nil {
			t.Errorf("%s still exists", gone)
		}
	}
	for _, f := range []string{
		".github/workflows/release.yml", ".github/workflows/build-release.yml",
		"scripts/release/update-manifests.sh", "scripts/release/render-homebrew-formula.sh",
		"install.sh",
	} {
		text := repoFile(t, f)
		for _, bad := range []string{"graphlume-full", "GraphLume.Full", "winget-full", "GraphlumeFull"} {
			if strings.Contains(text, bad) {
				t.Errorf("%s still names %q", f, bad)
			}
		}
	}
}

// The Homebrew formula installs the .tar.xz archives.
func TestHomebrewFormulaInstallsTheXzArchives(t *testing.T) {
	parallelTest(t)
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	script, _ := filepath.Abs(filepath.Join("..", "..", "scripts", "release", "render-homebrew-formula.sh"))
	out, err := exec.Command("bash", script, "v9.9.9", releaseSums(t, "v9.9.9")).CombinedOutput() //nolint:gosec // the repository's own script
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{
		"class Graphlume < Formula", `version "9.9.9"`,
		"/v9.9.9/graphlume_v9.9.9_darwin_arm64.tar.xz", `sha256 "` + strings.Repeat("a", 64) + `"`,
		"/v9.9.9/graphlume_v9.9.9_linux_amd64.tar.xz", `sha256 "` + strings.Repeat("d", 64) + `"`,
		`bin.install "graphlume"`,
	} {
		if !strings.Contains(string(out), want) {
			t.Errorf("formula lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(string(out), ".tar.gz") {
		t.Errorf("formula still names a .tar.gz archive:\n%s", out)
	}
	if out, err := exec.Command("bash", script, "v9.9.9", releaseSums(t, "v9.9.9"), "--full").CombinedOutput(); err == nil { //nolint:gosec // the repository's own script
		t.Errorf("render-homebrew-formula.sh still accepts --full:\n%s", out)
	}
}

// update-manifests.sh rewrites the one edition's manifests from SHA256SUMS
// and needs no full-edition files.
func TestUpdateManifestsRewritesThePackages(t *testing.T) {
	parallelTest(t)
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	root := t.TempDir()
	if out, err := exec.Command("cp", "-R", filepath.Join("..", "..", "packaging"), filepath.Join("..", "..", "server.json"), root).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	script, _ := filepath.Abs(filepath.Join("..", "..", "scripts", "release", "update-manifests.sh"))
	cmd := exec.Command("bash", script, "v9.9.9", releaseSums(t, "v9.9.9")) //nolint:gosec // the repository's own script
	cmd.Env = append(os.Environ(), "REPO_ROOT="+root, "RELEASE_DATE=2026-12-07")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	scoop, _ := os.ReadFile(filepath.Join(root, "packaging", "scoop", "graphlume.json"))
	winget, _ := os.ReadFile(filepath.Join(root, "packaging", "winget", "Sutrakam.GraphLume.installer.yaml"))
	brew, _ := os.ReadFile(filepath.Join(root, "packaging", "homebrew", "graphlume.rb"))
	for name, want := range map[string][]string{
		string(scoop):  {`"version": "9.9.9"`, "graphlume_v9.9.9_windows_amd64.zip", strings.Repeat("e", 64)},
		string(winget): {"PackageVersion: 9.9.9", "graphlume_v9.9.9_windows_amd64.zip", strings.ToUpper(strings.Repeat("e", 64))},
		string(brew):   {"class Graphlume < Formula", `version "9.9.9"`, "graphlume_v9.9.9_linux_arm64.tar.xz"},
	} {
		for _, w := range want {
			if !strings.Contains(name, w) {
				t.Errorf("lacks %q:\n%s", w, name)
			}
		}
	}
}

// The AUR package and the Nix sources name the .tar.xz archives.
func TestAURAndNixNameTheXzArchives(t *testing.T) {
	parallelTest(t)
	sums := releaseSums(t, "v9.9.9")
	if _, err := exec.LookPath("sh"); err == nil {
		script, _ := filepath.Abs(filepath.Join("..", "..", "scripts", "release", "render-aur.sh"))
		out := t.TempDir()
		if b, err := exec.Command("sh", script, "v9.9.9", sums, out).CombinedOutput(); err != nil { //nolint:gosec // the repository's own script
			t.Fatalf("%v\n%s", err, b)
		}
		for _, f := range []string{"PKGBUILD", ".SRCINFO"} {
			b, _ := os.ReadFile(filepath.Join(out, f)) //nolint:gosec // the test's own directory
			if !strings.Contains(string(b), "_linux_amd64.tar.xz") || strings.Contains(string(b), ".tar.gz") {
				t.Errorf("%s does not name the .tar.xz archives:\n%s", f, b)
			}
		}
	}
	if py, err := exec.LookPath("python3"); err == nil {
		script, _ := filepath.Abs(filepath.Join("..", "..", "scripts", "release", "render-nix.py"))
		b, err := exec.Command(py, "-I", script, "v9.9.9", sums).CombinedOutput() //nolint:gosec // the repository's own script
		if err != nil {
			t.Fatalf("%v\n%s", err, b)
		}
		if !strings.Contains(string(b), "graphlume_v9.9.9_darwin_arm64.tar.xz") || strings.Contains(string(b), ".tar.gz") {
			t.Errorf("render-nix.py does not name the .tar.xz archives:\n%s", b)
		}
	}
}

// Every script that unpacks a macOS or Linux release archive reads .tar.xz.
func TestReleaseScriptsReadTheXzArchives(t *testing.T) {
	parallelTest(t)
	for _, f := range []string{
		"scripts/release/build-linux-packages.sh", "scripts/release/build-npm.sh",
		"scripts/release/build-mcpb.sh", "scripts/release/sbom.sh",
	} {
		s := repoFile(t, f)
		if !strings.Contains(s, "tar -xJf") || strings.Contains(s, "tar -xzf") {
			t.Errorf("%s does not unpack the archives with tar -xJf", f)
		}
		if strings.Contains(s, "_linux_amd64.tar.gz") || strings.Contains(s, "$name.tar.gz") || strings.Contains(s, "${arch}.tar.gz") {
			t.Errorf("%s still names a .tar.gz release archive", f)
		}
	}
	if py := repoFile(t, "scripts/release/build-pypi.py"); !strings.Contains(py, `tarfile.open(archive, "r:xz")`) || strings.Contains(py, `"tar.gz"`) {
		t.Error("build-pypi.py does not read the .tar.xz archives")
	}
	if a := repoFile(t, "packaging/aqua/registry.yaml"); !strings.Contains(a, "format: tar.xz") {
		t.Error("the aqua registry entry does not name the .tar.xz format")
	}
}
