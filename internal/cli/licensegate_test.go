package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const gateMIT = "MIT License\n\nCopyright (c) 2024 Someone\n\nPermission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the \"Software\"), to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:\n\nThe above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.\n\nTHE SOFTWARE IS PROVIDED \"AS IS\", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.\n"

// gateProject indexes a small module that depends on one MIT module found in a
// temporary module cache and one the cache does not hold.
func gateProject(t *testing.T) string {
	t.Helper()
	root := isolate(t)
	cache := t.TempDir()
	t.Setenv("GOMODCACHE", cache)
	modDir := filepath.Join(cache, "example.com", "!licensed@v1.2.3")
	if err := os.MkdirAll(modDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modDir, "LICENSE"), []byte(gateMIT), 0o644); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, root, map[string]string{
		"go.mod":  "module example.com/shop\n\ngo 1.22\n\nrequire (\n\texample.com/Licensed v1.2.3\n\texample.com/missing v0.1.0\n)\n",
		"main.go": "package main\n\nfunc main() {}\n",
	})
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return root
}

func TestLicenseGateDenies(t *testing.T) {
	root := gateProject(t)
	writeFiles(t, root, map[string]string{".graphlume/licenses.yml": "deny: [MIT]\n"})
	out, err := run(t, root, "licenses", "--gate", "--policy", ".graphlume/licenses.yml")
	if err == nil {
		t.Fatalf("a denied licence must fail the gate:\n%s", out)
	}
	msg := err.Error() + out
	if !strings.Contains(msg, "example.com/Licensed") || !strings.Contains(msg, "denied") {
		t.Errorf("the failure must name the dependency and the verdict:\n%s", msg)
	}
	if !strings.Contains(msg, "example.com/missing") || !strings.Contains(msg, "unknown") {
		t.Errorf("an unknown licence needs review and must be listed:\n%s", msg)
	}

	// An exception with a reason lets both through.
	writeFiles(t, root, map[string]string{".graphlume/licenses.yml": `allow: [MIT]
exceptions:
  - package: example.com/missing
    reason: internal fork, owner confirmed
`})
	out, err = run(t, root, "licenses", "--gate", "--policy", ".graphlume/licenses.yml")
	if err != nil {
		t.Fatalf("policy should pass: %v\n%s", err, out)
	}

	// A policy file that is not there is an error, not a pass.
	if _, err := run(t, root, "licenses", "--gate", "--policy", ".graphlume/none.yml"); err == nil {
		t.Error("a missing policy file must fail")
	}
	// --policy without --gate is refused.
	if _, err := run(t, root, "licenses", "--policy", ".graphlume/licenses.yml"); err == nil {
		t.Error("--policy needs --gate")
	}
	// The policy gate has no binary check, no JSON form and no --check: each
	// is refused rather than silently skipped.
	for _, extra := range [][]string{{"--binary", "graphlume"}, {"--json"}, {"--check"}} {
		args := append([]string{"licenses", "--gate", "--policy", ".graphlume/licenses.yml"}, extra...)
		out, err := run(t, root, args...)
		if err == nil || !strings.Contains(err.Error()+out, extra[0]) {
			t.Errorf("%v: want a refusal naming %s, got %v\n%s", args, extra[0], err, out)
		}
	}
}

func TestLicenseNoticeFile(t *testing.T) {
	root := gateProject(t)
	out, err := run(t, root, "licenses", "--notice")
	if err != nil {
		t.Fatalf("licenses --notice: %v\n%s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(root, "THIRD_PARTY_NOTICES.md"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "example.com/Licensed") || !strings.Contains(s, "v1.2.3") || !strings.Contains(s, "MIT") {
		t.Errorf("notice lacks the licensed dependency:\n%s", s)
	}
	if !strings.Contains(s, "example.com/missing") || !strings.Contains(s, "unknown") {
		t.Errorf("notice must list the unknown one as unknown:\n%s", s)
	}
}

func TestSBOMFormatSPDX(t *testing.T) {
	root := gateProject(t)
	stdout, _, err := runSplit(t, root, "sbom", "--format", "spdx-json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, `"spdxVersion": "SPDX-2.3"`) || !strings.Contains(stdout, "example.com/Licensed") {
		t.Errorf("not an SPDX document:\n%s", stdout)
	}
	if _, _, err := runSplit(t, root, "sbom", "--format", "xml"); err == nil {
		t.Error("an unknown format must be refused")
	}
}
