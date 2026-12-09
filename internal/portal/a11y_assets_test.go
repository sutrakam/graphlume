package portal

import (
	"strings"
	"testing"
)

func assetText(t *testing.T, name string) string {
	t.Helper()
	b, err := assets.ReadFile("assets/" + name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(b)
}

// TestMapContrastModesCarryTierWithoutColour: the map must keep its tiers
// readable when the system forces colours or asks for more contrast.
func TestMapContrastModesCarryTierWithoutColour(t *testing.T) {
	t.Parallel()
	css := assetText(t, "app.css")
	for _, want := range []string{"@media (forced-colors: active)", "@media (prefers-contrast: more)"} {
		if !strings.Contains(css, want) {
			t.Errorf("app.css lacks %q", want)
		}
	}
	js := assetText(t, "map.js")
	for _, want := range []string{"forced-colors: active", "prefers-contrast: more", "TIER_GLYPH"} {
		if !strings.Contains(js, want) {
			t.Errorf("map.js lacks %q", want)
		}
	}
}

// TestMapHasViewAsTableToggle: every map offers its nodes and edges as a table.
func TestMapHasViewAsTableToggle(t *testing.T) {
	t.Parallel()
	js := assetText(t, "map.js")
	for _, want := range []string{"View as table", "mp-table", "renderTable"} {
		if !strings.Contains(js, want) {
			t.Errorf("map.js lacks %q", want)
		}
	}
	if !strings.Contains(assetText(t, "app.css"), ".mp-table") {
		t.Error("app.css lacks .mp-table rules")
	}
}
