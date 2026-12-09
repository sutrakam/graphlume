package cli

import (
	"errors"
	"slices"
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
	calls, _ := stubPackSel(t, available, install)
	return calls
}

// stubPackSel is stubPack that also keeps the selection the pack was asked for.
func stubPackSel(t *testing.T, available bool, install func(*guidedSetup) ([]string, error)) (*int, **indexer.PackSelection) {
	t.Helper()
	oa, oi := setupPackAvailable, setupInstallPack
	t.Cleanup(func() { setupPackAvailable, setupInstallPack = oa, oi })
	calls := 0
	var sel *indexer.PackSelection
	setupPackAvailable = func() bool { return available }
	setupInstallPack = func(s *guidedSetup, only *indexer.PackSelection) ([]string, error) {
		calls++
		sel = only
		return install(s)
	}
	return &calls, &sel
}

// The pack installs only the indexers the user agreed to, not every one it
// carries.
func TestSetupBundleAsksThePackForOnlyThePickedIndexers(t *testing.T) {
	h := newSetupHarness(t, true)
	_, sel := stubPackSel(t, true, func(*guidedSetup) ([]string, error) { return nil, nil })
	h.run(pythonAndTypeScriptRepo(t), "\n", false, false)
	if *sel == nil {
		t.Fatal("the pack was asked for everything it holds")
	}
	got := append([]indexer.Indexer(nil), (*sel).Indexers...)
	slices.Sort(got)
	py, _ := indexer.PinFor(indexer.LangPython)
	ts, _ := indexer.PinFor(indexer.LangTypeScript)
	want := []indexer.Indexer{py.Indexer, ts.Indexer}
	slices.Sort(want)
	if !slices.Equal(got, want) || (*sel).Node {
		t.Fatalf("selection %+v, want %v and no Node (node is on PATH)", **sel, want)
	}
}

// Node comes from the pack only when its offer was picked and a picked
// indexer runs on it.
func TestPackSelectionTakesNodeOnlyForAnIndexerThatNeedsIt(t *testing.T) {
	parallelTest(t)
	ix := func(i indexer.Indexer) indexer.SetupItem {
		return indexer.SetupItem{Key: "indexer:" + string(i), Kind: indexer.SetupIndexer, Install: &indexer.Install{Indexer: i}}
	}
	node := indexer.SetupItem{Key: "toolchain:node", Kind: indexer.SetupManagedNode}
	for _, c := range []struct {
		name   string
		picked []indexer.SetupItem
		want   bool
	}{
		{"npm indexer and node offer", []indexer.SetupItem{node, ix(indexer.SCIPPython)}, true},
		{"npm indexer, node on PATH", []indexer.SetupItem{ix(indexer.SCIPPython), ix(indexer.SCIPRuby)}, false},
		{"node offer, no indexer needs it", []indexer.SetupItem{node, ix(indexer.SCIPRuby)}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := packSelection(c.picked); got.Node != c.want {
				t.Fatalf("Node = %v, want %v (%+v)", got.Node, c.want, got)
			}
		})
	}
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
