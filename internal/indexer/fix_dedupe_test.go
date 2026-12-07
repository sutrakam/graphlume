package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// L1: one remedy per thing to do, however many projects need it, and the
// Svelte converter a Svelte project lacks is offered too.
func TestFixesForListsEachRemedyOnce(t *testing.T) {
	ts := mustPin(t, LangTypeScript)
	plan := Plan{ManagedNode: true,
		Steps: []Step{
			{Project: Project{Language: LangTypeScript, Dir: "a"}, Indexer: ts.Indexer, Pin: ts, NeedsProvision: true},
			{Project: Project{Language: LangTypeScript, Dir: "b"}, Indexer: ts.Indexer, Pin: ts, NeedsProvision: true},
			{Project: Project{Language: LangPython, Dir: "c"}, Indexer: SCIPPython, NeedsManagedNode: true},
			{Project: Project{Language: LangPython, Dir: "d"}, Indexer: SCIPPython, NeedsManagedNode: true},
			{Project: Project{Language: LangJava, Dir: "e"}, Indexer: SCIPJava, Blocked: true, Reason: "same reason"},
			{Project: Project{Language: LangJava, Dir: "f"}, Indexer: SCIPJava, Blocked: true, Reason: "same reason"},
		},
		SvelteProjects: []string{"a"},
	}
	count := map[string]int{}
	for _, f := range FixesFor(plan) {
		count[string(f.Kind)+" "+f.What]++
	}
	for k, n := range count {
		if n > 1 {
			t.Errorf("%q listed %d times", k, n)
		}
	}
	want := 0
	for _, f := range FixesFor(plan) {
		if f.Kind == FixInstallPin && f.Pin.Indexer == Svelte2TSX {
			want++
		}
	}
	if pin := Svelte2TSXPin(); safePin(pin) && want != 1 {
		t.Errorf("svelte2tsx offered %d times, want once", want)
	}
}

// L1: StageToolchains points installs at the folder being staged; two at
// once each fill their own folder.
func TestStageToolchainsConcurrently(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	pack := rubyPack(t)
	var wg sync.WaitGroup
	dests := []string{filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b"), filepath.Join(t.TempDir(), "c")}
	errs := make([]error, len(dests))
	for i, d := range dests {
		wg.Go(func() {
			prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
			_, errs[i] = prov.StageToolchains(context.Background(), pack, d)
		})
	}
	wg.Wait()
	for i, d := range dests {
		if errs[i] != nil {
			t.Errorf("%s: %v", d, errs[i])
			continue
		}
		if _, err := os.Stat(filepath.Join(d, "scip-ruby@9.9.9", "bin", "scip-ruby")); err != nil {
			t.Errorf("%s lacks scip-ruby: %v", d, err)
		}
	}
}

// L1: with no toolchain directory, a 1.0 binary is left where it is rather
// than moved into a "bin" folder relative to wherever GraphLume runs.
func TestMigrateLegacyBinaryNeedsAToolchainDir(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs os.UserCacheDir to fail, which XDG_CACHE_HOME does on Linux")
	}
	t.Setenv(ToolchainDirEnv, "")
	t.Setenv("XDG_CACHE_HOME", "relative")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(t.TempDir())
	if ToolchainDir(SCIPRuby, "1") != "" {
		t.Skip("a toolchain directory is still found")
	}
	body := "#!/bin/sh\n"
	legacy := GraphlumeBinDir()
	if err := os.MkdirAll(legacy, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "scip-ruby"), []byte(body), 0o755); err != nil { //nolint:gosec // test stand-in executable
		t.Fatal(err)
	}
	pin := Pin{Indexer: SCIPRuby, Version: "1", Binary: "scip-ruby", Channel: ChannelStandaloneRelease, ReleaseSHA256: sha256Hex(body)}
	if moved, _ := migrateLegacyBinary(pin); moved {
		t.Fatal("moved into a relative directory")
	}
	if _, err := os.Stat("bin"); !os.IsNotExist(err) {
		t.Fatal("a relative bin directory was created")
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
