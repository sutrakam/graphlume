package indexer

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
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
	p := packWith(t, hostPlatform(), map[string]string{"release/evil-1.0": "#!/bin/sh\necho pwned\n"})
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
	var py bundleEntry
	for _, e := range bundleEntries() {
		if e.Kind == "npm" && strings.Contains(e.Name, "scip-python") {
			py = e
		}
	}
	p := packWith(t, hostPlatform(), map[string]string{py.Path: "not the real tarball"})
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

// tarMembers reads a .tar.gz into name -> content.
func tarMembers(t *testing.T, p string) map[string]string {
	t.Helper()
	f, err := os.Open(p) //nolint:gosec // test file
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	out := map[string]string{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(tr)
		out[h.Name] = string(b)
	}
}

func findEntry(es []bundleEntry, kind, name string) (bundleEntry, bool) {
	for _, e := range es {
		if e.Kind == kind && e.Name == name {
			return e, true
		}
	}
	return bundleEntry{}, false
}

// A pack is built for its target, not for the machine building it.
func TestBundleEntriesResolvePerPlatform(t *testing.T) {
	win := bundleEntriesFor("windows/amd64")
	if n, ok := findEntry(win, "node", "node"); !ok || !strings.HasSuffix(n.Source, "node-v24.22.3-win-x64.zip") {
		t.Errorf("windows pack node = %+v %v", n, ok)
	}
	if ra, ok := findEntry(win, "release", "rust-analyzer"); !ok || !strings.HasSuffix(ra.Source, "rust-analyzer-x86_64-pc-windows-msvc.zip") {
		t.Errorf("windows pack rust-analyzer = %+v %v", ra, ok)
	}
	if _, ok := findEntry(win, "release", "scip-ruby"); ok {
		t.Error("the windows pack carries scip-ruby, which publishes no windows asset")
	}
	musl := bundleEntriesFor("linux-musl/amd64")
	if _, ok := findEntry(musl, "node", "node"); ok {
		t.Error("the musl pack carries Node, whose official builds need glibc")
	}
	if ra, ok := findEntry(musl, "release", "rust-analyzer"); !ok || !strings.Contains(ra.Source, "unknown-linux-musl") {
		t.Errorf("musl pack rust-analyzer = %+v %v", ra, ok)
	}
	musl64 := bundleEntriesFor("linux-musl/arm64")
	if _, ok := findEntry(musl64, "node", "node"); ok {
		t.Error("the arm64 musl pack carries Node, whose official builds need glibc")
	}
	if _, ok := findEntry(musl64, "release", "rust-analyzer"); ok {
		t.Error("rust-analyzer publishes no arm64 musl build; the pack must not name one")
	}
	if !slices.Contains(PackPlatforms, "linux-musl/arm64") {
		t.Error("no linux-musl/arm64 pack is built")
	}
	mac := bundleEntriesFor("darwin/arm64")
	for _, want := range []string{"scip-clang", "scip-ruby", "rust-analyzer"} {
		if _, ok := findEntry(mac, "release", want); !ok {
			t.Errorf("darwin/arm64 pack lacks %s", want)
		}
	}
	for _, p := range PackPlatforms {
		if err := ValidPackPlatform(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	if err := ValidPackPlatform("plan9/386"); err == nil || !strings.Contains(err.Error(), "linux-musl/amd64") {
		t.Errorf("an unknown platform: %v", err)
	}
}

func TestWritePackArchiveRecordsItsPlatform(t *testing.T) {
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "release"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "release", "tool-1"), []byte("bin"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := bundleEntry{Path: "release/tool-1", Kind: "release", Name: "tool", Version: "1", SHA256: "ab", License: "MIT", Source: "https://example.invalid/tool"}
	out := filepath.Join(t.TempDir(), "pack.tar.gz")
	if err := writePackArchive(out, "linux/arm64", []bundleEntry{e}, src); err != nil {
		t.Fatal(err)
	}
	m := tarMembers(t, out)
	if !strings.Contains(m["manifest.json"], `"platform": "linux/arm64"`) {
		t.Errorf("manifest = %s", m["manifest.json"])
	}
	if m["release/tool-1"] != "bin" || !strings.Contains(m["licenses/NOTICE.txt"], "tool 1\tMIT") {
		t.Errorf("members = %v", m)
	}
}

// packWith writes a .tar.gz holding manifest.json for platform (none when
// platform is "") and files, and returns its path.
func packWith(t *testing.T, platform string, files map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "pack.tar.gz")
	f, err := os.Create(p) //nolint:gosec // test file
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	add := func(name, body string) {
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if platform != "" {
		add("manifest.json", `{"platform": "`+platform+`", "entries": []}`)
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		add(n, files[n])
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestInstallFromBundleRefusesAnotherPlatformsPack(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	other := "windows/amd64"
	if hostPlatform() == other {
		other = "linux/arm64"
	}
	prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	got, err := prov.InstallFromBundle(context.Background(), packWith(t, other, nil))
	if err == nil || len(got) != 0 || !strings.Contains(err.Error(), "toolchain pack for "+other) ||
		!strings.Contains(err.Error(), "--platform "+hostPlatform()) {
		t.Fatalf("got %v, err %v", got, err)
	}
}

func TestInstallFromBundleRefusesAFileWithNoManifest(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	_, err := prov.InstallFromBundle(context.Background(), packWith(t, "", map[string]string{"x": "y"}))
	if err == nil || !strings.Contains(err.Error(), "not a GraphLume toolchain pack") {
		t.Fatalf("err = %v", err)
	}
}

// GRAPHLUME_OFFLINE forbids the network; a pack on disk is how an offline
// machine gets its indexers, so it must still install (each file checked
// against its pin). A policy or config lock still refuses it.
func TestInstallFromBundleWorksUnderGraphlumeOffline(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a bundle from fake tarballs")
	}
	t.Setenv(ToolchainDirEnv, t.TempDir())
	t.Setenv("GRAPHLUME_OFFLINE", "1")
	var py bundleEntry
	for _, e := range bundleEntries() {
		if e.Kind == "npm" && strings.Contains(e.Name, "scip-python") {
			py = e
		}
	}
	p := packWith(t, hostPlatform(), map[string]string{py.Path: "not the real tarball"})
	prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	prov.Restrictions.DownloadsForbiddenBy = "environment (GRAPHLUME_OFFLINE=1)"
	_, err := prov.InstallFromBundle(context.Background(), p)
	if err == nil {
		t.Fatal("a tampered entry was installed")
	}
	if strings.Contains(err.Error(), "forbid") || strings.Contains(err.Error(), "not downloading") {
		t.Fatalf("GRAPHLUME_OFFLINE refused a local pack: %v", err)
	}
}

// A pack whose entry matches its pin installs under GRAPHLUME_OFFLINE, and
// the same pack is refused when a user or repository lock sits under the
// environment layer. The pin is a stand-in standalone release for this
// platform so the bytes in the pack can match it.
func TestInstallFromBundleInstallsUnderGraphlumeOfflineUnlessALockSitsUnderIt(t *testing.T) {
	t.Setenv("GRAPHLUME_OFFLINE", "1")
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
	no := false
	env := security.Layer{Name: "environment (GRAPHLUME_OFFLINE=1)", Environment: true, AllowNetworkDownloads: &no}
	pack := packWith(t, hostPlatform(), map[string]string{"release/scip-ruby-9.9.9": body})

	t.Run("environment alone", func(t *testing.T) {
		t.Setenv(ToolchainDirEnv, t.TempDir())
		prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}, Platform: hostPlatform()}
		prov.Restrictions, _ = security.Merge(env)
		got, err := prov.InstallFromBundle(context.Background(), pack)
		if err != nil || !slices.Contains(got, "scip-ruby@9.9.9") {
			t.Fatalf("got %v, err %v; want scip-ruby@9.9.9 installed", got, err)
		}
		b, err := os.ReadFile(filepath.Join(ToolchainDir(SCIPRuby, "9.9.9"), "bin", "scip-ruby"))
		if err != nil || string(b) != body {
			t.Fatalf("installed binary = %q, %v", b, err)
		}
	})
	for _, lock := range []string{"user config /home/u/.config/graphlume/config.yml", "repo config /r/.graphlume.yml"} {
		t.Run(lock, func(t *testing.T) {
			t.Setenv(ToolchainDirEnv, t.TempDir())
			prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}, Platform: hostPlatform()}
			prov.Restrictions, _ = security.Merge(env, security.Layer{Name: lock, AllowNetworkDownloads: &no})
			got, err := prov.InstallFromBundle(context.Background(), pack)
			if err == nil || len(got) != 0 || !strings.Contains(err.Error(), lock) {
				t.Fatalf("got %v, err %v; want a refusal naming %s", got, err, lock)
			}
			if _, err := os.Stat(filepath.Join(ToolchainDir(SCIPRuby, "9.9.9"), "bin", "scip-ruby")); err == nil {
				t.Fatal("a locked machine installed from the pack")
			}
		})
	}
}

// GRAPHLUME_OFFLINE is the strongest layer named, but a user or repository
// lock under it still refuses a pack.
func TestInstallFromBundleRefusedByAConfigLockUnderGraphlumeOffline(t *testing.T) {
	no := false
	env := security.Layer{Name: "environment (GRAPHLUME_OFFLINE=1)", Environment: true, AllowNetworkDownloads: &no}
	for _, lock := range []string{"user config /home/u/.config/graphlume/config.yml", "repo config /r/.graphlume.yml"} {
		t.Run(lock, func(t *testing.T) {
			t.Setenv(ToolchainDirEnv, t.TempDir())
			prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
			prov.Restrictions, _ = security.Merge(env, security.Layer{Name: lock, AllowNetworkDownloads: &no})
			_, err := prov.InstallFromBundle(context.Background(), packWith(t, hostPlatform(), nil))
			if err == nil || !strings.Contains(err.Error(), "forbids installing indexers") || !strings.Contains(err.Error(), lock) {
				t.Fatalf("err = %v, want a refusal naming %s", err, lock)
			}
		})
	}
}

func TestInstallFromBundleRefusedByAPolicyLock(t *testing.T) {
	t.Setenv(ToolchainDirEnv, t.TempDir())
	prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	prov.Restrictions.DownloadsForbiddenBy = "OS policy (/etc/graphlume/policy.yml)"
	_, err := prov.InstallFromBundle(context.Background(), packWith(t, hostPlatform(), nil))
	if err == nil || !strings.Contains(err.Error(), "forbids installing indexers") {
		t.Fatalf("err = %v", err)
	}
}

// A pack installs only the indexers asked for, and Node only when asked: the
// user agreed to those offers, not to every toolchain the pack carries.
func TestInstallFromBundleInstallsOnlyTheSelection(t *testing.T) {
	if _, ok := managedNodePins[hostPlatform()]; !ok {
		t.Skip("no managed Node for this platform")
	}
	t.Setenv(download.OfflineEnv, "")
	files := map[string]string{}
	release := func(ix Indexer, bin string) platformPin {
		body := "#!/bin/sh\necho " + bin + " 9.9.9\n"
		sum := sha256.Sum256([]byte(body))
		files["release/"+bin+"-9.9.9"] = body
		return platformPin{
			base: Pin{Indexer: ix, Version: "9.9.9", Binary: bin, Channel: ChannelStandaloneRelease},
			user: Pin{Indexer: ix, Binary: bin, Channel: ChannelUser},
			assets: map[string]releaseAsset{hostPlatform(): {
				URL: "https://example.invalid/" + bin, SHA256: hex.EncodeToString(sum[:]),
			}},
		}
	}
	savedPins, savedNode := platformPins, managedNodePins
	t.Cleanup(func() { platformPins, managedNodePins = savedPins, savedNode })
	platformPins = []platformPin{release(SCIPRuby, "scip-ruby"), release(SCIPClang, "scip-clang")}
	node := fakeNodeTarball(t)
	sum := sha256.Sum256([]byte(node))
	managedNodePins = map[string]nodePin{hostPlatform(): {Version: "99.0.0",
		URL: "https://example.invalid/node-v99.0.0.tar.gz", SHA256: hex.EncodeToString(sum[:])}}
	files["node/node-v99.0.0.tar.gz"] = node
	pack := packWith(t, hostPlatform(), files)

	for _, c := range []struct {
		name string
		sel  *PackSelection
		want []string
	}{
		{"one indexer", &PackSelection{Indexers: []Indexer{SCIPRuby}}, []string{"scip-ruby@9.9.9"}},
		{"one indexer and Node", &PackSelection{Indexers: []Indexer{SCIPRuby}, Node: true}, []string{"scip-ruby@9.9.9", "node@99.0.0"}},
		{"everything", nil, []string{"scip-ruby@9.9.9", "scip-clang@9.9.9", "node@99.0.0"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(ToolchainDirEnv, t.TempDir())
			prov := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}, Platform: hostPlatform()}
			got, err := prov.InstallFromBundleOnly(context.Background(), pack, c.sel)
			if err != nil {
				t.Fatal(err)
			}
			sort.Strings(got)
			want := append([]string(nil), c.want...)
			sort.Strings(want)
			if !slices.Equal(got, want) {
				t.Fatalf("installed %v, want %v", got, want)
			}
		})
	}
}

// fakeNodeTarball is a Node release archive holding only bin/node.
func fakeNodeTarball(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	body := "#!/bin/sh\necho v99.0.0\n"
	if err := tw.WriteHeader(&tar.Header{Name: "node-v99.0.0/bin/node", Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(tw, body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}
