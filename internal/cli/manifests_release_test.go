package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestManifestsCoverWindowsArm64 runs update-manifests.sh against a fixture
// release that ships windows_arm64 archives and bundles, then parses the
// generated Scoop, winget, MCP registry manifests and checks the aqua
// registry: each names the windows_arm64 asset with its own checksum, and the
// amd64 entries keep theirs.
func TestManifestsCoverWindowsArm64(t *testing.T) {
	parallelTest(t)
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	const (
		tag     = "v9.9.9"
		armHash = "7777777777777777777777777777777777777777777777777777777777777777" // releaseSums' windows_arm64 line
		mcpbArm = "8888888888888888888888888888888888888888888888888888888888888888"
	)
	root := manifestTree(t)

	sums := releaseSums(t, tag)
	mcpbSums := filepath.Join(t.TempDir(), "MCPB_SHA256SUMS")
	var mb strings.Builder
	for i, suffix := range []string{"darwin_universal", "windows_amd64", "windows_arm64", "linux_amd64", "linux_arm64"} {
		h := strings.Repeat(string("abcde"[i]), 64)
		if suffix == "windows_arm64" {
			h = mcpbArm
		}
		mb.WriteString(h + "  graphlume_" + tag + "_" + suffix + ".mcpb\n")
	}
	if err := os.WriteFile(mcpbSums, []byte(mb.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	script, _ := filepath.Abs(filepath.Join("..", "..", "scripts", "release", "update-manifests.sh"))
	cmd := exec.Command("bash", script, tag, sums, mcpbSums) //nolint:gosec // the repository's own script
	cmd.Env = append(os.Environ(), "REPO_ROOT="+root, "RELEASE_DATE=2026-12-09")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	base := "https://github.com/sutrakam/graphlume/releases/download/" + tag

	// Scoop: an arm64 architecture entry beside 64bit.
	var scoop struct {
		Architecture map[string]struct {
			URL  string `json:"url"`
			Hash string `json:"hash"`
		} `json:"architecture"`
	}
	scoopText, _ := os.ReadFile(filepath.Join(root, "packaging", "scoop", "graphlume.json")) //nolint:gosec // the test's own directory
	if err := json.Unmarshal(scoopText, &scoop); err != nil {
		t.Fatal(err)
	}
	if got := scoop.Architecture["arm64"]; got.URL != base+"/graphlume_"+tag+"_windows_arm64.zip" || got.Hash != armHash {
		t.Errorf("scoop arm64 entry %+v", got)
	}
	if got := scoop.Architecture["64bit"]; !strings.HasSuffix(got.URL, "_windows_amd64.zip") {
		t.Errorf("scoop 64bit entry overwritten: %+v", got)
	}

	// winget: a second installer block for arm64, each with its own URL and hash.
	winget, _ := os.ReadFile(filepath.Join(root, "packaging", "winget", "Sutrakam.GraphLume.installer.yaml")) //nolint:gosec // the test's own directory
	wantArm := "- Architecture: arm64\n  InstallerUrl: " + base + "/graphlume_" + tag + "_windows_arm64.zip\n  InstallerSha256: " + strings.ToUpper(armHash)
	if !strings.Contains(string(winget), wantArm) {
		t.Errorf("winget lacks the arm64 installer block:\n%s", winget)
	}
	if !strings.Contains(string(winget), "_windows_amd64.zip") {
		t.Errorf("winget amd64 installer overwritten:\n%s", winget)
	}

	// aqua: the registry entry lists windows/arm64 as a supported environment.
	aqua, _ := os.ReadFile(filepath.Join(root, "packaging", "aqua", "registry.yaml")) //nolint:gosec // the test's own directory
	if !strings.Contains(string(aqua), "- windows/arm64") {
		t.Errorf("aqua registry lacks windows/arm64 in supported_envs:\n%s", aqua)
	}

	// MCP registry: a windows_arm64 bundle entry with its own checksum.
	var sj struct {
		Packages []struct {
			RegistryType string `json:"registryType"`
			Identifier   string `json:"identifier"`
			FileSHA256   string `json:"fileSha256"`
		} `json:"packages"`
	}
	serverText, _ := os.ReadFile(filepath.Join(root, "server.json")) //nolint:gosec // the test's own directory
	if err := json.Unmarshal(serverText, &sj); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range sj.Packages {
		if p.RegistryType == "mcpb" && strings.HasSuffix(p.Identifier, "/graphlume_"+tag+"_windows_arm64.mcpb") {
			found = true
			if p.FileSHA256 != mcpbArm {
				t.Errorf("server.json windows_arm64 bundle fileSha256 %q", p.FileSHA256)
			}
		}
	}
	if !found {
		t.Errorf("server.json has no windows_arm64 mcpb package:\n%s", serverText)
	}

	// The bundle builder produces the windows_arm64 .mcpb from the archive.
	if !strings.Contains(repoFile(t, "scripts/release/build-mcpb.sh"), `"graphlume_${tag}_windows_arm64.zip"`) {
		t.Error("build-mcpb.sh does not build a windows_arm64 bundle")
	}
}

// manifestTree copies every file update-manifests.sh rewrites (packaging/,
// server.json, CITATION.cff and the VS Code manifests) into a temporary
// directory, so the script can run against it with REPO_ROOT.
func manifestTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if out, err := exec.Command("cp", "-R", filepath.Join("..", "..", "packaging"), filepath.Join("..", "..", "server.json"),
		filepath.Join("..", "..", "CITATION.cff"), root).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	vs := filepath.Join(root, "editors", "vscode")
	if err := os.MkdirAll(vs, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"package.json", "package-lock.json"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "editors", "vscode", f)) //nolint:gosec // the repository's own file
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(vs, f), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// update-manifests.sh stamps the release's version into the VS Code manifest
// and its lock file, and the version and RELEASE_DATE into CITATION.cff,
// leaving the rest of each file as it was.
func TestUpdateManifestsStampsCitationAndVSCode(t *testing.T) {
	parallelTest(t)
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	root := manifestTree(t)
	script, _ := filepath.Abs(filepath.Join("..", "..", "scripts", "release", "update-manifests.sh"))
	cmd := exec.Command("bash", script, "v9.9.9", releaseSums(t, "v9.9.9")) //nolint:gosec // the repository's own script
	cmd.Env = append(os.Environ(), "REPO_ROOT="+root, "RELEASE_DATE=2026-12-31")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	cff, _ := os.ReadFile(filepath.Join(root, "CITATION.cff")) //nolint:gosec // the test's own directory
	if !strings.HasPrefix(string(cff), "cff-version: 1.2.0\n") {
		t.Errorf("cff-version was rewritten:\n%s", cff)
	}
	for _, want := range []string{"\nversion: \"9.9.9\"\n", "\ndate-released: \"2026-12-31\"\n", "\nabstract: \"A local-first code knowledge graph"} {
		if !strings.Contains(string(cff), want) {
			t.Errorf("CITATION.cff lacks %q:\n%s", want, cff)
		}
	}

	var pkg struct {
		Version     string `json:"version"`
		Description string `json:"description"`
	}
	pkgText, _ := os.ReadFile(filepath.Join(root, "editors", "vscode", "package.json")) //nolint:gosec // the test's own directory
	if err := json.Unmarshal(pkgText, &pkg); err != nil {
		t.Fatal(err)
	}
	if pkg.Version != "9.9.9" || pkg.Description == "" {
		t.Errorf("editors/vscode/package.json version %q, description %q", pkg.Version, pkg.Description)
	}
	var lock struct {
		Version  string `json:"version"`
		Packages map[string]struct {
			Version string `json:"version"`
		} `json:"packages"`
	}
	lockText, _ := os.ReadFile(filepath.Join(root, "editors", "vscode", "package-lock.json")) //nolint:gosec // the test's own directory
	if err := json.Unmarshal(lockText, &lock); err != nil {
		t.Fatal(err)
	}
	if lock.Version != "9.9.9" || lock.Packages[""].Version != "9.9.9" {
		t.Errorf("editors/vscode/package-lock.json version %q, packages[\"\"] version %q", lock.Version, lock.Packages[""].Version)
	}
}

// The VS Code extension is packaged from its own folder, so it carries copies
// of the repository's licence files. Its npm tests compare them too, but those
// run only at the end of publish.sh --verify.
func TestVSCodeExtensionCarriesTheRepositoryLicenceFiles(t *testing.T) {
	for _, name := range []string{"LICENSE", "NOTICE"} {
		if repoFile(t, "editors/vscode/"+name) != repoFile(t, name) {
			t.Errorf("editors/vscode/%s differs from %s; copy the repository's file over it", name, name)
		}
	}
}
