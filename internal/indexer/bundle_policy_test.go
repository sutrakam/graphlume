package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// rubyPack is a pack holding a stand-in scip-ruby release whose bytes match a
// pin set up for this test.
func rubyPack(t *testing.T) string {
	t.Helper()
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
	return packWith(t, hostPlatform(), map[string]string{"release/scip-ruby-9.9.9": body})
}

func rubyInstalled() bool {
	_, err := os.Stat(filepath.Join(ToolchainDir(SCIPRuby, "9.9.9"), "bin", "scip-ruby"))
	return err == nil
}

// H6: a pack installs under the same provisioning policy as a download:
// never refuses, prompt needs a yes, auto and --yes proceed.
func TestInstallFromBundleHonoursProvisionPolicy(t *testing.T) {
	pack := rubyPack(t)
	t.Run("never", func(t *testing.T) {
		t.Setenv(ToolchainDirEnv, t.TempDir())
		prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionNever, Audit: &MemoryAudit{}, Platform: hostPlatform()}
		got, err := prov.InstallFromBundle(context.Background(), pack)
		if err == nil || len(got) != 0 || !strings.Contains(err.Error(), "never") || rubyInstalled() {
			t.Fatalf("got %v, err %v", got, err)
		}
	})
	t.Run("prompt without a yes", func(t *testing.T) {
		t.Setenv(ToolchainDirEnv, t.TempDir())
		prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionPrompt, Audit: &MemoryAudit{}, Platform: hostPlatform()}
		got, err := prov.InstallFromBundle(context.Background(), pack)
		if !errors.Is(err, ErrProvisionNeedsConsent) || len(got) != 0 || rubyInstalled() {
			t.Fatalf("got %v, err %v", got, err)
		}
	})
	t.Run("prompt with --yes", func(t *testing.T) {
		t.Setenv(ToolchainDirEnv, t.TempDir())
		prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionPrompt, AssumeYes: true, Audit: &MemoryAudit{}, Platform: hostPlatform()}
		got, err := prov.InstallFromBundle(context.Background(), pack)
		if err != nil || !slices.Contains(got, "scip-ruby@9.9.9") {
			t.Fatalf("got %v, err %v", got, err)
		}
	})
}

// H6: a pack that holds part of an npm closure is an error, not a silent
// skip that exits 0.
func TestInstallFromBundleRefusesAnIncompleteNPMClosure(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	m, ok := NPMManifestFor(SCIPTypeScript)
	if !ok || len(m.Deps) == 0 {
		t.Skip("scip-typescript has no dependencies to leave out")
	}
	pack := packWith(t, hostPlatform(), map[string]string{npmBundlePath(m.Top): "top only"})
	prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	got, err := prov.InstallFromBundle(context.Background(), pack)
	if err == nil || len(got) != 0 || !strings.Contains(err.Error(), string(SCIPTypeScript)) {
		t.Fatalf("got %v, err %v; want the incomplete closure named", got, err)
	}
}

// H6: an indexer the selection asks for that the pack does not hold is an
// error.
func TestInstallFromBundleRefusesAMissingSelectedIndexer(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	got, err := prov.InstallFromBundleOnly(context.Background(), packWith(t, hostPlatform(), nil), &PackSelection{Indexers: []Indexer{SCIPPython}})
	if err == nil || len(got) != 0 || !strings.Contains(err.Error(), string(SCIPPython)) {
		t.Fatalf("got %v, err %v", got, err)
	}
}
