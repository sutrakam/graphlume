package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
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

func stubPack(t *testing.T, available bool, install func(*guidedSetup) ([]string, error)) *int {
	t.Helper()
	oa, oi := setupPackAvailable, setupInstallPack
	t.Cleanup(func() { setupPackAvailable, setupInstallPack = oa, oi })
	calls := 0
	setupPackAvailable = func() bool { return available }
	setupInstallPack = func(s *guidedSetup) ([]string, error) { calls++; return install(s) }
	return &calls
}

func pinRef(t *testing.T, l indexer.Language) string {
	t.Helper()
	pin, ok := indexer.PinFor(l)
	if !ok {
		t.Fatalf("no pin for %s", l)
	}
	return string(pin.Indexer) + "@" + pin.Version
}

// One yes, one download: the pack holds both indexers.
func TestSetupBundleInstallsFromOnePack(t *testing.T) {
	h := newSetupHarness(t, true)
	calls := stubPack(t, true, func(*guidedSetup) ([]string, error) {
		return []string{pinRef(t, indexer.LangPython), pinRef(t, indexer.LangTypeScript)}, nil
	})
	out := h.run(pythonAndTypeScriptRepo(t), "\n", false, false)
	if *calls != 1 || len(h.provision) != 0 {
		t.Fatalf("pack calls %d, item installs %v", *calls, h.provision)
	}
	if strings.Count(out, "(from the pack)") != 2 {
		t.Fatalf("output:\n%s", out)
	}
	mustContain(t, out, "Compiler proof is set up: 2 of 2")
}

// A pack that fails leaves each offer to its own install, and says so.
func TestSetupBundleFallsBackWhenThePackFails(t *testing.T) {
	h := newSetupHarness(t, true)
	stubPack(t, true, func(*guidedSetup) ([]string, error) { return nil, errors.New("boom") })
	out := h.run(pythonAndTypeScriptRepo(t), "\n", false, false)
	if len(h.provision) != 2 {
		t.Fatalf("provisioned %v, want both", h.provision)
	}
	mustContain(t, out, "The toolchain pack did not install (boom); installing each one instead")
}

// A dev build has no pack: nothing about one is said or tried.
func TestSetupBundleWithoutAPackInstallsEachOne(t *testing.T) {
	h := newSetupHarness(t, true)
	calls := stubPack(t, false, func(*guidedSetup) ([]string, error) { return nil, indexer.ErrNoPack })
	out := h.run(pythonAndTypeScriptRepo(t), "\n", false, false)
	if *calls != 0 || len(h.provision) != 2 || strings.Contains(out, "toolchain pack") || strings.Contains(out, "from the pack") {
		t.Fatalf("calls %d, provisioned %v:\n%s", *calls, h.provision, out)
	}
}
