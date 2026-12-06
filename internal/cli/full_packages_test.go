package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func fullSums(t *testing.T, tag string) string {
	t.Helper()
	var b strings.Builder
	for i, n := range []string{
		"graphlume_" + tag + "_darwin_arm64.tar.gz", "graphlume_" + tag + "_darwin_amd64.tar.gz",
		"graphlume_" + tag + "_linux_arm64.tar.gz", "graphlume_" + tag + "_linux_amd64.tar.gz",
		"graphlume_" + tag + "_windows_amd64.zip",
		"graphlume-full_" + tag + "_darwin_arm64.tar.gz", "graphlume-full_" + tag + "_darwin_amd64.tar.gz",
		"graphlume-full_" + tag + "_linux_arm64.tar.gz", "graphlume-full_" + tag + "_linux_amd64.tar.gz",
		"graphlume-full_" + tag + "_windows_amd64.zip",
	} {
		b.WriteString(strings.Repeat(string("abcdef012c"[i]), 64) + "  " + n + "\n")
	}
	p := filepath.Join(t.TempDir(), "SHA256SUMS")
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestHomebrewFullFormulaInstallsTheToolchains(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	script, _ := filepath.Abs(filepath.Join("..", "..", "scripts", "release", "render-homebrew-formula.sh"))
	out, err := exec.Command("bash", script, "v9.9.9", fullSums(t, "v9.9.9"), "--full").CombinedOutput() //nolint:gosec // the repository's own script
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{
		"class GraphlumeFull < Formula", `version "9.9.9"`, `conflicts_with "graphlume"`,
		"graphlume-full_v9.9.9_darwin_arm64.tar.gz", `sha256 "` + strings.Repeat("f", 64) + `"`,
		`bin.install "bin/graphlume"`, `(share/"graphlume").install "share/graphlume/toolchains"`,
		`system bin/"graphlume", "doctor", "--verify-toolchains"`,
	} {
		if !strings.Contains(string(out), want) {
			t.Errorf("formula lacks %q:\n%s", want, out)
		}
	}
	lean, err := exec.Command("bash", script, "v9.9.9", fullSums(t, "v9.9.9")).CombinedOutput() //nolint:gosec // the repository's own script
	if err != nil || !strings.Contains(string(lean), "class Graphlume < Formula") || strings.Contains(string(lean), "graphlume-full_") {
		t.Errorf("the lean formula changed: %v\n%s", err, lean)
	}
}

func TestUpdateManifestsRewritesTheFullPackages(t *testing.T) {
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
	cmd := exec.Command("bash", script, "v9.9.9", fullSums(t, "v9.9.9")) //nolint:gosec // the repository's own script
	cmd.Env = append(os.Environ(), "REPO_ROOT="+root, "RELEASE_DATE=2026-12-07")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	scoop, _ := os.ReadFile(filepath.Join(root, "packaging", "scoop", "graphlume-full.json"))
	winget, _ := os.ReadFile(filepath.Join(root, "packaging", "winget-full", "Sutrakam.GraphLume.Full.installer.yaml"))
	brew, _ := os.ReadFile(filepath.Join(root, "packaging", "homebrew", "graphlume-full.rb"))
	for name, want := range map[string][]string{
		string(scoop):  {`"version": "9.9.9"`, "graphlume-full_v9.9.9_windows_amd64.zip", strings.Repeat("c", 64), `"bin": "bin\\graphlume.exe"`},
		string(winget): {"PackageVersion: 9.9.9", "graphlume-full_v9.9.9_windows_amd64.zip", strings.ToUpper(strings.Repeat("c", 64)), `RelativeFilePath: bin\graphlume.exe`},
		string(brew):   {"class GraphlumeFull", `version "9.9.9"`},
	} {
		for _, w := range want {
			if !strings.Contains(name, w) {
				t.Errorf("lacks %q:\n%s", w, name)
			}
		}
	}
}
