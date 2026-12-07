package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func resetShipped() { shipped.once = sync.Once{}; shipped.root, shipped.dirs = "", nil }

func withShipped(t *testing.T, root string) {
	t.Helper()
	old := shippedRoot
	shippedRoot = func() string { return root }
	resetShipped()
	t.Cleanup(func() { shippedRoot = old; resetShipped() })
}

// writeShippedFile writes body at rel under root and returns its marker line.
func writeShippedFile(t *testing.T, root, rel, body string) shippedFile {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil { //nolint:gosec // a stand-in executable
		t.Fatal(err)
	}
	return shippedFile{Path: rel, Size: int64(len(body)), SHA256: "00"}
}

func writeMarker(t *testing.T, root, platform string, files ...shippedFile) {
	t.Helper()
	b, _ := json.Marshal(shippedManifest{Platform: platform, Files: files})
	if err := os.WriteFile(filepath.Join(root, ShippedMarker), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

var shippedTool = Pin{Indexer: "tool", Version: "1", Binary: "tool", Channel: ChannelStandaloneRelease}

func TestShippedToolchainsAreFoundBesideTheBinary(t *testing.T) {
	cache := t.TempDir()
	t.Setenv(ToolchainDirEnv, cache)
	root := t.TempDir()
	writeMarker(t, root, hostPlatform(), writeShippedFile(t, root, "tool@1/bin/tool", "x"))
	withShipped(t, root)
	got, ok := pinnedBinary(shippedTool)
	if !ok || got != filepath.Join(root, "tool@1", "bin", "tool") {
		t.Fatalf("pinnedBinary = %q %v", got, ok)
	}
	if ShippedToolchainsDir() != root {
		t.Fatalf("ShippedToolchainsDir = %q", ShippedToolchainsDir())
	}
	// Installs never go to the shipped folder.
	if d := ToolchainDir("tool", "1"); d != filepath.Join(cache, "tool@1") {
		t.Fatalf("ToolchainDir = %q, want the cache", d)
	}
}

func TestShippedToolchainWithAWrongSizeIsIgnored(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	root := t.TempDir()
	f := writeShippedFile(t, root, "tool@1/bin/tool", "x")
	f.Size = 2
	writeMarker(t, root, hostPlatform(), f)
	withShipped(t, root)
	if got, ok := pinnedBinary(shippedTool); ok {
		t.Fatalf("a truncated shipped file was used: %s", got)
	}
}

func TestShippedToolchainsForAnotherPlatformAreIgnored(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	root := t.TempDir()
	other := "windows/amd64"
	if hostPlatform() == other {
		other = "linux/arm64"
	}
	writeMarker(t, root, other, writeShippedFile(t, root, "tool@1/bin/tool", "x"))
	withShipped(t, root)
	if _, ok := pinnedBinary(shippedTool); ok || ShippedToolchainsDir() != "" {
		t.Fatal("another platform's toolchains were used")
	}
}

func TestToolchainDirEnvComesBeforeTheShippedFolder(t *testing.T) {
	env := t.TempDir()
	t.Setenv(ToolchainDirEnv, env)
	writeShippedFile(t, env, "tool@1/bin/tool", "y")
	root := t.TempDir()
	writeMarker(t, root, hostPlatform(), writeShippedFile(t, root, "tool@1/bin/tool", "x"))
	withShipped(t, root)
	if got, _ := pinnedBinary(shippedTool); got != filepath.Join(env, "tool@1", "bin", "tool") {
		t.Fatalf("pinnedBinary = %q, want the GRAPHLUME_TOOLCHAIN_DIR copy", got)
	}
}

// What the runner searches includes the shipped bin directory, so a full
// edition's indexers are ready and init offers nothing for them.
func TestShippedBinDirsAreSearched(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	pin := Pins()[0]
	name := string(pin.Indexer) + "@" + pin.Version
	root := t.TempDir()
	writeMarker(t, root, hostPlatform(), writeShippedFile(t, root, name+"/bin/x", "x"))
	withShipped(t, root)
	if !slices.Contains(toolchainBinDirs(), filepath.Join(root, name, "bin")) {
		t.Fatalf("toolchainBinDirs = %v", toolchainBinDirs())
	}
}

func TestShippedMarkerRefusesAPathOutsideItsFolder(t *testing.T) {
	root := t.TempDir()
	writeMarker(t, root, hostPlatform(), shippedFile{Path: "../escape", Size: 1})
	if _, err := readShippedManifest(root); err == nil {
		t.Fatal("a marker path outside the folder was accepted")
	}
}

func TestVerifyShippedToolchainsNamesAChangedFile(t *testing.T) {
	root := t.TempDir()
	writeShippedFile(t, root, "tool@1/bin/tool", "abc")
	writeShippedFile(t, root, "tool@1/LICENSE", "MIT")
	if err := WriteShippedManifest(root, hostPlatform()); err != nil {
		t.Fatal(err)
	}
	m, err := readShippedManifest(root)
	if err != nil || len(m.Files) != 2 || m.Files[0].Path != "tool@1/LICENSE" || len(m.Files[0].SHA256) != 64 {
		t.Fatalf("marker = %+v, %v", m, err)
	}
	if bad, err := VerifyShippedToolchains(root); err != nil || len(bad) != 0 {
		t.Fatalf("a fresh folder: %v %v", bad, err)
	}
	// Same size, other bytes: the runtime check (presence and size) still
	// accepts it; the on-demand re-hash does not.
	writeShippedFile(t, root, "tool@1/bin/tool", "abd")
	withShipped(t, root)
	if _, ok := pinnedBinary(shippedTool); !ok {
		t.Fatal("the runtime check hashed the file")
	}
	if bad, _ := VerifyShippedToolchains(root); len(bad) != 1 || bad[0] != "tool@1/bin/tool" {
		t.Fatalf("bad = %v", bad)
	}
	if _, err := VerifyShippedToolchains(t.TempDir()); err == nil {
		t.Fatal("a folder with no marker verified")
	}
}

func TestStageToolchainsRefusesAPackThatInstallsNothing(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	dest := filepath.Join(t.TempDir(), "share", "graphlume", "toolchains")
	prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	_, err := prov.StageToolchains(context.Background(), packWith(t, "windows/amd64", nil), dest)
	if err == nil || !strings.Contains(err.Error(), "installed nothing") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("a failed stage left its folder")
	}
	if ToolchainsDir() != os.Getenv(ToolchainDirEnv) {
		t.Fatal("the staging root outlived StageToolchains")
	}
}

func TestStageToolchainsRefusesAnExistingFolder(t *testing.T) {
	prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	_, err := prov.StageToolchains(context.Background(), packWith(t, "linux/amd64", nil), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "exists") {
		t.Fatalf("err = %v", err)
	}
}

// pathRunner finds every tool at one fixed path.
type pathRunner struct {
	*fakeRunner
	path string
}

func (r pathRunner) LookPath(string) (string, error) { return r.path, nil }

// A copy found in the full edition's folder is said to be shipped, so
// `indexers list` does not call it one found on PATH; a PATH copy is not.
func TestAvailableMarksAShippedCopy(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	root := t.TempDir()
	writeMarker(t, root, hostPlatform(), writeShippedFile(t, root, "tool@1/bin/tool", "x"))
	withShipped(t, root)
	shippedCopy := filepath.Join(root, "tool@1", "bin", "tool")
	p := &Provisioner{Runner: pathRunner{newFakeRunner(), shippedCopy}}
	inst, ok := p.Available(context.Background(), shippedTool)
	if !ok || !inst.Shipped || !inst.Preexisting {
		t.Fatalf("shipped copy: %+v %v", inst, ok)
	}
	p = &Provisioner{Runner: pathRunner{newFakeRunner(), filepath.Join(t.TempDir(), "tool")}}
	if inst, ok := p.Available(context.Background(), shippedTool); !ok || inst.Shipped {
		t.Fatalf("PATH copy: %+v %v", inst, ok)
	}
}

// A staged folder is the full edition's, read by every user of it (the
// container image runs as its own user, not the one that staged it), so
// nothing in it may be private to the stager.
func TestStageToolchainsLeavesEverythingReadableByAll(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes")
	}
	t.Setenv(ToolchainDirEnv, t.TempDir())
	body := "#!/bin/sh\necho fake-ruby 9.9.9\n"
	sum := sha256.Sum256([]byte(body))
	saved := platformPins
	t.Cleanup(func() { platformPins = saved })
	platformPins = []platformPin{{
		base: Pin{Indexer: SCIPRuby, Language: LangRuby, Version: "9.9.9", Binary: "scip-ruby", Channel: ChannelStandaloneRelease},
		user: Pin{Indexer: SCIPRuby, Language: LangRuby, Binary: "scip-ruby", Channel: ChannelUser},
		assets: map[string]releaseAsset{hostPlatform(): {
			URL: "https://example.invalid/scip-ruby", SHA256: hex.EncodeToString(sum[:]),
		}},
	}}
	pack := packWith(t, hostPlatform(), map[string]string{"release/scip-ruby-9.9.9": body})
	dest := filepath.Join(t.TempDir(), "share", "graphlume", "toolchains")
	prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}, Platform: hostPlatform()}
	if _, err := prov.StageToolchains(context.Background(), pack, dest); err != nil {
		t.Fatal(err)
	}
	var bin string
	err := filepath.WalkDir(dest, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		mode := fi.Mode().Perm()
		switch {
		case d.IsDir() && mode&0o005 != 0o005:
			t.Errorf("%s is %v: other users cannot enter it", p, mode)
		case !d.IsDir() && mode&0o004 == 0:
			t.Errorf("%s is %v: other users cannot read it", p, mode)
		}
		if d.Name() == "scip-ruby" && !d.IsDir() {
			bin = p
			if mode&0o001 == 0 {
				t.Errorf("%s is %v: other users cannot run it", p, mode)
			}
		}
		return nil
	})
	if err != nil || bin == "" {
		t.Fatalf("walk: %v, binary found: %q", err, bin)
	}
}
