package cli

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

// server.json is the template the release fills: it names the release in
// CHANGELOG.md's top section (1.1.0; there is no 1.0.1), every package names
// that version, and the registry name is the npm package's mcpName.
func TestServerJSONIsTheReleaseTemplate(t *testing.T) {
	parallelTest(t)
	var sj struct {
		Name     string `json:"name"`
		Version  string `json:"version"`
		Packages []struct {
			RegistryType string `json:"registryType"`
			Identifier   string `json:"identifier"`
			Version      string `json:"version"`
			Runtime      []struct {
				Description string `json:"description"`
			} `json:"runtimeArguments"`
		} `json:"packages"`
	}
	if err := json.Unmarshal([]byte(repoFile(t, "server.json")), &sj); err != nil {
		t.Fatal(err)
	}
	top := regexp.MustCompile(`(?m)^## \[(\d+\.\d+\.\d+)\]`).FindStringSubmatch(repoFile(t, "CHANGELOG.md"))
	if top == nil || sj.Version != top[1] {
		t.Fatalf("server.json version %q, CHANGELOG's latest release %v", sj.Version, top)
	}
	var mcpb struct{ Version string }
	_ = json.Unmarshal([]byte(repoFile(t, "packaging/mcpb/manifest.json")), &mcpb)
	if mcpb.Version != sj.Version {
		t.Errorf("packaging/mcpb/manifest.json version %q, server.json %q", mcpb.Version, sj.Version)
	}
	var npm struct {
		Name    string `json:"name"`
		MCPName string `json:"mcpName"`
	}
	_ = json.Unmarshal([]byte(repoFile(t, "packaging/npm/graphlume/package.json")), &npm)
	if npm.MCPName != sj.Name {
		t.Errorf("npm mcpName %q, server.json name %q", npm.MCPName, sj.Name)
	}
	tag := "v" + sj.Version
	kinds := map[string]int{}
	for _, p := range sj.Packages {
		kinds[p.RegistryType]++
		switch p.RegistryType {
		case "oci":
			if !strings.HasSuffix(p.Identifier, ":"+sj.Version) {
				t.Errorf("oci identifier %q does not end in :%s", p.Identifier, sj.Version)
			}
			for _, a := range p.Runtime {
				if strings.Contains(a.Description, "must already hold an index") {
					t.Error("the oci description says an index must exist; serve answers with how to build one")
				}
			}
		case "mcpb":
			if !strings.Contains(p.Identifier, "/"+tag+"/graphlume_"+tag+"_") {
				t.Errorf("mcpb identifier %q does not name %s", p.Identifier, tag)
			}
		case "npm":
			if p.Identifier != npm.Name || p.Version != sj.Version {
				t.Errorf("npm package %q@%q, want %q@%q", p.Identifier, p.Version, npm.Name, sj.Version)
			}
		case "pypi":
			// The registry verifies a PyPI package by the mcp-name token in
			// its long description, which build-pypi.py takes from README.md.
			if p.Identifier != "graphlume" || p.Version != sj.Version {
				t.Errorf("pypi package %q@%q, want graphlume@%q", p.Identifier, p.Version, sj.Version)
			}
			if !strings.Contains(repoFile(t, "README.md"), "mcp-name: "+sj.Name+" ") {
				t.Errorf("README.md has no `mcp-name: %s` token for the registry to verify the PyPI package", sj.Name)
			}
		}
	}
	// Five bundles: macOS universal, Windows amd64 and arm64, Linux amd64 and arm64.
	if kinds["oci"] != 1 || kinds["mcpb"] != 5 || kinds["npm"] != 1 || kinds["pypi"] != 1 {
		t.Errorf("package kinds %v, want 1 oci, 5 mcpb, 1 npm, 1 pypi", kinds)
	}
	wf := repoFile(t, ".github/workflows/release.yml")
	if !strings.Contains(wf, "server.json says") || !strings.Contains(wf, "npm view") || !strings.Contains(wf, "pypi.org/pypi/graphlume/") {
		t.Error("the mcp-registry job does not check the stamped version against the tag, or the npm and PyPI packages before listing them")
	}
}
