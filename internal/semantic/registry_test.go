package semantic

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"
)

func TestRegistryPins(t *testing.T) {
	ps := Pins()
	if len(ps) == 0 || ps[0].ModelID != DefaultModelID {
		t.Fatalf("the default model %q must be the first pin", DefaultModelID)
	}
	seen := map[string]bool{}
	for _, p := range ps {
		if seen[p.ModelID] || seen[p.AssetName] {
			t.Errorf("%s: duplicate id or asset name", p.ModelID)
		}
		seen[p.ModelID], seen[p.AssetName] = true, true
		if len(p.UpstreamCommit) != 40 || strings.Trim(p.UpstreamCommit, "0123456789abcdef") != "" {
			t.Errorf("%s: upstream commit %q is not a full SHA-1", p.ModelID, p.UpstreamCommit)
		}
		if len(p.SHA256) != 64 || strings.Trim(p.SHA256, "0123456789abcdef") != "" {
			t.Errorf("%s: asset SHA-256 %q is not pinned", p.ModelID, p.SHA256)
		}
		if p.Size <= 0 || p.Dim <= 0 || p.License == "" || !strings.HasSuffix(p.AssetName, ".glsm") {
			t.Errorf("%s: incomplete pin %+v", p.ModelID, p)
		}
		if got, ok := LookupPin(p.ModelID); !ok || got != p {
			t.Errorf("%s: LookupPin disagrees with Pins", p.ModelID)
		}
	}
	if _, ok := LookupPin("no-such-model"); ok {
		t.Error("LookupPin found a model that is not pinned")
	}
}

// TestPinnedAssetMatchesItsFile checks a locally built asset against its
// pin. It runs only when GRAPHLUME_SEMANTIC_MODEL names an asset.
func TestPinnedAssetMatchesItsFile(t *testing.T) {
	path := os.Getenv("GRAPHLUME_SEMANTIC_MODEL")
	if path == "" {
		t.Skip("set GRAPHLUME_SEMANTIC_MODEL to run")
	}
	b, err := os.ReadFile(path) // #nosec G304 -- test input named by the developer
	if err != nil {
		t.Fatal(err)
	}
	a, err := Decode(b, Expect{})
	if err != nil {
		t.Fatal(err)
	}
	pin, ok := LookupPin(a.Header.ModelID)
	if !ok {
		t.Skipf("%s is not a pinned model", a.Header.ModelID)
	}
	sum := sha256.Sum256(b)
	if got := hex.EncodeToString(sum[:]); got != pin.SHA256 || int64(len(b)) != pin.Size {
		t.Errorf("%s: asset is %s (%d bytes), pinned %s (%d bytes)", pin.ModelID, got, len(b), pin.SHA256, pin.Size)
	}
	h := a.Header
	if h.UpstreamRepo != pin.UpstreamRepo || h.UpstreamCommit != pin.UpstreamCommit || h.License != pin.License || h.Dim != pin.Dim {
		t.Errorf("%s: header provenance %s@%s %s dim %d disagrees with the pin", pin.ModelID, h.UpstreamRepo, h.UpstreamCommit, h.License, h.Dim)
	}
}

// TestDefaultModelIsBlinkCode pins the plan §3 choice: blink-code-16M at a
// fixed upstream commit, and nothing else. blink-8M is eval-only and never
// hosted, so the binary must neither offer nor load it.
func TestDefaultModelIsBlinkCode(t *testing.T) {
	if DefaultModelID != "blink-code-16m-int8" {
		t.Fatalf("default model is %q", DefaultModelID)
	}
	want := map[string]string{
		"blink-code-16m-int8": "minishlab/blink-code-16M@2ffade466e57c827b49480cdb20aa69569467f6d",
	}
	ps := Pins()
	if len(ps) != len(want) {
		t.Errorf("%d pins, want exactly %d", len(ps), len(want))
	}
	for _, p := range ps {
		if got := p.UpstreamRepo + "@" + p.UpstreamCommit; got != want[p.ModelID] {
			t.Errorf("%s: pinned to %s, want %s", p.ModelID, got, want[p.ModelID])
		}
		if p.AssetName != p.ModelID+".glsm" || p.Dim != 256 || p.License != "MIT" {
			t.Errorf("%s: unexpected pin %+v", p.ModelID, p)
		}
	}
}

// TestPinsNameTheirReleaseURLAndLicense: every pin downloads from the
// immutable models-v1 release, by asset name, and carries the licence text
// that is written beside the cached asset.
func TestPinsNameTheirReleaseURLAndLicense(t *testing.T) {
	for _, p := range Pins() {
		want := "https://github.com/sutrakam/graphlume/releases/download/models-v1/" + p.AssetName
		if got := p.URL(); got != want {
			t.Errorf("%s: URL %q, want %q", p.ModelID, got, want)
		}
		for _, s := range []string{"MIT License", p.UpstreamRepo, p.UpstreamCommit, "THE SOFTWARE IS PROVIDED \"AS IS\""} {
			if !strings.Contains(p.LicenseText, s) {
				t.Errorf("%s: licence text lacks %q", p.ModelID, s)
			}
		}
	}
}

// TestEvalOnlyModelsAreNotPinned: blink-8M is eval-only and never hosted
// (plan §3), so it has no pin: no release URL, no download, no load.
func TestEvalOnlyModelsAreNotPinned(t *testing.T) {
	for _, id := range []string{"blink-8m-int8", "blink-8m"} {
		if _, ok := LookupPin(id); ok {
			t.Errorf("%s is pinned in the binary; it is eval-only and never hosted", id)
		}
	}
	for _, p := range Pins() {
		if strings.Contains(strings.ToLower(p.UpstreamRepo), "blink-8m") {
			t.Errorf("%s pins %s, an eval-only model", p.ModelID, p.UpstreamRepo)
		}
	}
}

// TestLicenceInventsNoCopyrightHolder: the upstream repository has no
// LICENSE file and its card names no copyright holder for the weights (plan
// §3), so the licence beside the asset carries no copyright line. It states
// the declaration, the attribution and the source instead.
func TestLicenceInventsNoCopyrightHolder(t *testing.T) {
	for _, p := range Pins() {
		for _, line := range strings.Split(p.LicenseText, "\n") {
			if strings.HasPrefix(strings.TrimSpace(strings.ToLower(line)), "copyright") {
				t.Errorf("%s: the licence has a copyright line: %q", p.ModelID, line)
			}
		}
		for _, want := range []string{"declares the MIT license", "no LICENSE file", "names no copyright", "Attribution:",
			"Stephan Tulkens", "Thomas van Dongen", "https://huggingface.co/" + p.UpstreamRepo, p.UpstreamCommit} {
			if !strings.Contains(p.LicenseText, want) {
				t.Errorf("%s: the licence lacks %q", p.ModelID, want)
			}
		}
	}
}
