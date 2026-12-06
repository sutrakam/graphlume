package cli

import (
	"strings"
	"testing"
)

func pythonAndTypeScriptRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"py/pyproject.toml": "[project]\nname = \"x\"\n",
		"py/app.py":         "def f():\n    return 1\n",
		"web/package.json":  "{\"name\":\"w\"}\n",
		"web/tsconfig.json": "{}\n",
		"web/index.ts":      "export const a = 1;\n",
	})
	return dir
}

// Two things GraphLume sets up itself are one question, one table and one
// numbered progress line each, not a question per language.
func TestSetupBundlesWhatGraphLumeInstallsItself(t *testing.T) {
	h := newSetupHarness(t, true)
	out := h.run(pythonAndTypeScriptRepo(t), "\n", false, false)
	mustContain(t, out, "Compiler proof for this repository", "scip-python", "scip-typescript",
		"Set up all 2 now?", "[1/2]", "[2/2]", "Compiler proof is set up: 2 of 2")
	if n := strings.Count(out, "[Y/n]"); n != 1 {
		t.Fatalf("asked %d times, want once:\n%s", n, out)
	}
	if len(h.provision) != 2 {
		t.Fatalf("provisioned %v, want both indexers", h.provision)
	}
}

// A no declines them all, remembers it, and installs nothing.
func TestSetupBundleNoInstallsNothing(t *testing.T) {
	h := newSetupHarness(t, true)
	out := h.run(pythonAndTypeScriptRepo(t), "n\n", false, false)
	mustContain(t, out, "Skipped. Those languages stay graded")
	if len(h.provision) != 0 {
		t.Fatalf("provisioned %v after a no", h.provision)
	}
}

// --yes needs no question at all.
func TestSetupBundleYesFlagAsksNothing(t *testing.T) {
	h := newSetupHarness(t, true)
	out := h.run(pythonAndTypeScriptRepo(t), "", true, false)
	if strings.Contains(out, "[Y/n]") {
		t.Fatalf("--yes asked:\n%s", out)
	}
	if len(h.provision) != 2 {
		t.Fatalf("provisioned %v, want both", h.provision)
	}
}
