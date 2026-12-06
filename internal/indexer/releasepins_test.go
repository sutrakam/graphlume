package indexer

import (
	"strings"
	"testing"
)

// withPlatformPins makes the pin tables those of platform for one test. Not
// for parallel tests: it swaps package state.
func withPlatformPins(t *testing.T, platform string) {
	t.Helper()
	savedPins, savedUser := pins, userPins
	pins, userPins = pinsFor(platform)
	t.Cleanup(func() { pins, userPins = savedPins, savedUser })
}

func pinIn(ps []Pin, ix Indexer) (Pin, bool) {
	for _, p := range ps {
		if p.Indexer == ix {
			return p, true
		}
	}
	return Pin{}, false
}

func TestPinsForPlatform(t *testing.T) {
	t.Parallel()
	const ra = "https://github.com/rust-lang/rust-analyzer/releases/download/2026-11-16/rust-analyzer-"
	all := []Indexer{SCIPClang, SCIPRustAnalyzer, SCIPRuby}
	for _, tc := range []struct {
		platform    string
		fetch, user []Indexer
		raAsset     string
		raKind      ReleaseArchive
	}{
		{"darwin/arm64", all, nil, "aarch64-apple-darwin.gz", ArchiveGz},
		{"darwin/amd64", []Indexer{SCIPRustAnalyzer}, []Indexer{SCIPClang, SCIPRuby}, "x86_64-apple-darwin.gz", ArchiveGz},
		{"linux/amd64", all, nil, "x86_64-unknown-linux-gnu.gz", ArchiveGz},
		{"linux/arm64", []Indexer{SCIPRustAnalyzer}, []Indexer{SCIPClang, SCIPRuby}, "aarch64-unknown-linux-gnu.gz", ArchiveGz},
		{"linux-musl/amd64", []Indexer{SCIPRustAnalyzer}, []Indexer{SCIPClang, SCIPRuby}, "x86_64-unknown-linux-musl.gz", ArchiveGz},
		{"linux-musl/arm64", nil, all, "", ""},
		{"windows/amd64", []Indexer{SCIPRustAnalyzer}, []Indexer{SCIPClang, SCIPRuby}, "x86_64-pc-windows-msvc.zip", ArchiveZip},
		{"windows/arm64", []Indexer{SCIPRustAnalyzer}, []Indexer{SCIPClang, SCIPRuby}, "aarch64-pc-windows-msvc.zip", ArchiveZip},
		{"freebsd/amd64", nil, all, "", ""},
	} {
		fetch, user := pinsFor(tc.platform)
		if _, ok := pinIn(fetch, SCIPGo); !ok {
			t.Errorf("%s: the fixed pins are missing", tc.platform)
		}
		for _, ix := range tc.fetch {
			p, ok := pinIn(fetch, ix)
			if !ok || p.Channel != ChannelStandaloneRelease || p.verifiable() != nil ||
				!strings.HasPrefix(p.ReleaseURL, "https://github.com/") || len(p.ReleaseSHA256) != 64 || p.Version == "" {
				t.Errorf("%s: %s should be a verified download: %+v", tc.platform, ix, p)
			}
			if _, dup := pinIn(user, ix); dup {
				t.Errorf("%s: %s is both pinned and user-installed", tc.platform, ix)
			}
		}
		for _, ix := range tc.user {
			p, ok := pinIn(user, ix)
			if !ok || p.Channel != ChannelUser || p.Version != "" || p.InstallHint == "" || p.verifiable() == nil {
				t.Errorf("%s: %s should be user-installed with a hint: %+v", tc.platform, ix, p)
			}
		}
		if tc.raAsset != "" {
			p, _ := pinIn(fetch, SCIPRustAnalyzer)
			if p.ReleaseURL != ra+tc.raAsset || p.ReleaseArchive != tc.raKind {
				t.Errorf("%s: rust-analyzer = %s (%q)", tc.platform, p.ReleaseURL, p.ReleaseArchive)
			}
			if strings.HasPrefix(tc.platform, "windows/") && p.ReleaseEntry != "rust-analyzer.exe" {
				t.Errorf("%s: entry = %q", tc.platform, p.ReleaseEntry)
			}
		}
	}
}

func TestBundleCarriesThePinnedReleases(t *testing.T) {
	withPlatformPins(t, "linux/amd64")
	got := map[string]string{}
	for _, e := range bundleEntries() {
		got[e.Path] = e.SHA256
	}
	for path, sum := range map[string]string{
		"release/scip-clang-0.4.1":         "a434d26a079fd80e1996ba79276cb1ef86b2b2ad28b13e24386285db32c59046",
		"release/rust-analyzer-2026-11-16": "4a08727a03094e5114db4438e4bd1d6182cc26eff37d6962115ea1ec1a491ca3",
		"release/scip-ruby-0.5.1":          "3b0eec58c00d2c742e182fc9070a048d933ff6485098bcc3e3c8b28fbcf32c8e",
	} {
		if got[path] != sum {
			t.Errorf("bundle entry %s = %q, want %s", path, got[path], sum)
		}
	}
}
