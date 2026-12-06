package indexer

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func TestBundleEntriesNameEveryPinnedFile(t *testing.T) {
	es := bundleEntries()
	var npm, node int
	for _, e := range es {
		switch e.Kind {
		case "npm":
			npm++
			if !strings.HasPrefix(e.SHA512, "sha512-") {
				t.Errorf("%s: no sha512", e.Path)
			}
		case "node":
			node++
		}
		if strings.Contains(e.Path, "..") || strings.HasPrefix(e.Path, "/") {
			t.Errorf("unsafe path %q", e.Path)
		}
	}
	if npm != 28 { // scip-typescript + 4 deps, scip-python, svelte2tsx + 22 deps, typescript 5.9.3 once
		t.Fatalf("npm entries = %d", npm)
	}
	if len(nodePinsForHost()) > 0 && node != 1 {
		t.Fatalf("node entries = %d", node)
	}
}

func TestInstallFromBundleRefusesAnUnpinnedEntry(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	p := filepath.Join(t.TempDir(), "pack.tar.gz")
	f, _ := os.Create(p)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	body := "#!/bin/sh\necho pwned\n"
	_ = tw.WriteHeader(&tar.Header{Name: "release/evil-1.0", Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(body))})
	_, _ = tw.Write([]byte(body))
	_ = tw.Close()
	_ = gz.Close()
	_ = f.Close()
	prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	got, err := prov.InstallFromBundle(context.Background(), p)
	if err != nil {
		t.Fatalf("InstallFromBundle: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("installed from an unpinned entry: %v", got)
	}
}

func TestInstallFromBundleInstallsAVerifiedNPMClosure(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a bundle from fake tarballs")
	}
	t.Setenv(ToolchainDirEnv, t.TempDir())
	// A bundle holding scip-python's tarball with the WRONG bytes: the pin's
	// SHA-512 must refuse it even though the bundle names it.
	p := filepath.Join(t.TempDir(), "pack.tar.gz")
	f, _ := os.Create(p)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	var py bundleEntry
	for _, e := range bundleEntries() {
		if e.Kind == "npm" && strings.Contains(e.Name, "scip-python") {
			py = e
		}
	}
	body := "not the real tarball"
	_ = tw.WriteHeader(&tar.Header{Name: py.Path, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))})
	_, _ = tw.Write([]byte(body))
	_ = tw.Close()
	_ = gz.Close()
	_ = f.Close()
	prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	got, err := prov.InstallFromBundle(context.Background(), p)
	if err == nil || len(got) != 0 {
		t.Fatalf("a tampered bundle entry was installed: %v %v", got, err)
	}
}

func TestBundleCarriesTheSvelteClosure(t *testing.T) {
	names := map[string]bool{}
	for _, e := range bundleEntries() {
		names[e.Name+"@"+e.Version] = true
	}
	for _, want := range []string{"svelte2tsx@0.7.63", "svelte@5.57.3", "typescript@5.9.3", "acorn@8.19.0"} {
		if !names[want] {
			t.Errorf("bundle lacks %s", want)
		}
	}
}
