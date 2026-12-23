package portal

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The brand is the Sutrakam kit's (github.com/sutrakam/.github, assets/
// card-graphlume-{light,dark}.png and the org banner): an X of four ink nodes
// joined through a teal hub with a halo ring, no tile, and the teal sampled
// from those images. Light: hub #0e9f8e, ink #12142a. Dark: hub #2dd4bf, ink
// #eceef6 on navy. The kit's light teal is 3.3:1 on white, enough for a mark
// and too little for text, so links and buttons in light use the darker teal
// #0a7468 (the v1.0.0 README badge's colour).
var kit = struct {
	light, dark struct{ hub, ink, accent string }
}{
	light: struct{ hub, ink, accent string }{"#0e9f8e", "#12142a", "#0a7468"},
	dark:  struct{ hub, ink, accent string }{"#2dd4bf", "#eceef6", "#2dd4bf"},
}

// retiredAccents are colours that are not the brand: the Google blues the
// portal used until the kit was followed (2026-12-01), and the Tailwind blues
// and emeralds the documentation SVGs used before that.
var retiredAccents = []string{
	"#1967d2", "#1a73e8", "#174ea6", "#8ab4f8", "#aecbfa", "#e8f0fe", "#0284c7", "#38bdf8",
	"#1e3a8a", "#1e40af", "#1d4ed8", "#2563eb", "#3b82f6", "#60a5fa", "#93c5fd", "#bfdbfe",
	"#064e3b", "#065f46", "#047857", "#059669", "#10b981", "#34d399", "#6ee7b7", "#a7f3d0", "#d1fae5",
}

func TestTheBrandIsTheSutrakamKit(t *testing.T) {
	all := themes(t)
	for i, name := range []string{"light", "dark (system)", "dark (chosen)"} {
		want := kit.light
		if i > 0 {
			want = kit.dark
		}
		for token, v := range map[string]string{"brand": want.hub, "brand-ink": want.ink, "accent": want.accent} {
			if got := strings.ToLower(all[i][token]); got != v {
				t.Errorf("%s: --%s is %s; the kit says %s", name, token, got, v)
			}
		}
	}
}

func TestTheLogoIsTheKitsMark(t *testing.T) {
	page := asset(t, "index.html")
	logo := regexp.MustCompile(`(?s)<svg class="logo".*?</svg>`).FindString(page)
	if logo == "" {
		t.Fatal("index.html has no svg.logo")
	}
	if strings.Contains(logo, "<rect") {
		t.Error("the logo is drawn on a tile; the kit's mark has none")
	}
	for class, n := range map[string]int{"logo-node": 4, "logo-hub": 1, "logo-halo": 1, "logo-edge": 1} {
		if got := strings.Count(logo, `class="`+class+`"`); got != n {
			t.Errorf("the logo has %d %s; want %d", got, class, n)
		}
	}
	if !regexp.MustCompile(`<span class="brand-name">graphlume</span>`).MatchString(page) {
		t.Error("the wordmark is not the kit's lowercase graphlume")
	}
}

func TestTheFaviconsAreTheKitsMarkInBothThemes(t *testing.T) {
	fav := strings.ToLower(asset(t, "favicon.svg"))
	for _, want := range []string{kit.light.hub, kit.light.ink, kit.dark.hub, kit.dark.ink, "prefers-color-scheme: dark"} {
		if !strings.Contains(fav, want) {
			t.Errorf("favicon.svg lacks %s", want)
		}
	}
	if strings.Contains(fav, "<rect") {
		t.Error("favicon.svg draws a tile; the kit's mark has none")
	}
	for _, c := range retiredAccents {
		if strings.Contains(fav, c) {
			t.Errorf("favicon.svg uses %s, which is not the brand", c)
		}
	}

	// Studio is private and left out of the public tree; there the check has
	// nothing to compare.
	if _, err := os.Stat(filepath.Join("..", "studio", "assets")); os.IsNotExist(err) {
		return
	}
	studio := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("..", "studio", "assets", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if !bytes.Equal([]byte(asset(t, "favicon.svg")), studio("favicon.svg")) {
		t.Error("the studio favicon.svg differs from the portal's; they are one mark")
	}
	// Studio's rail is dark, so its logo takes the kit's dark hub.
	tokens := string(studio("tokens.css"))
	if m := regexp.MustCompile(`--logo-1:\s*(#[0-9a-fA-F]{6})`).FindStringSubmatch(tokens); m == nil || strings.ToLower(m[1]) != kit.dark.hub {
		t.Errorf("the studio tokens.css --logo-1 = %v; want the kit's hub %s", m, kit.dark.hub)
	}
	if !regexp.MustCompile(`<link rel="icon" href="favicon\.svg"`).Match(studio("index.html")) {
		t.Error("the studio index.html does not link favicon.svg")
	}
}

func TestReadmeBadgeAndDocSVGsUseTheBrand(t *testing.T) {
	readme, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	// The badges are neutral (111315) except the release badge, which carries
	// the brand teal that holds white text.
	release := regexp.MustCompile(`img\.shields\.io/github/v/release/[^)\s]*color=([0-9A-Fa-f]{6})`).FindStringSubmatch(string(readme))
	if release == nil || "#"+strings.ToLower(release[1]) != kit.light.accent {
		t.Errorf("README.md: the release badge's colour is %v; the brand is %s", release, kit.light.accent)
	}
	for _, m := range regexp.MustCompile(`img\.shields\.io/[^)\s]*(?:color=|-)([0-9A-Fa-f]{6})\b`).FindAllStringSubmatch(string(readme), -1) {
		for _, c := range retiredAccents {
			if "#"+strings.ToLower(m[1]) == c {
				t.Errorf("README.md: a badge uses %s, which is not the brand", c)
			}
		}
	}
	svgs, err := filepath.Glob(filepath.Join("..", "..", "docs", "assets", "*.svg"))
	if err != nil {
		t.Fatal(err)
	}
	// The public tree leaves out the SVG sources of images it ships as PNG;
	// the README's flow diagrams (scripts/brand/diagrams.py) are SVG there too.
	for _, p := range svgs {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		s := strings.ToLower(string(b))
		for _, c := range retiredAccents {
			if strings.Contains(s, c) {
				t.Errorf("%s uses %s, which is not the brand", filepath.Base(p), c)
			}
		}
		hub := kit.light.accent
		if strings.Contains(filepath.Base(p), "dark") {
			hub = kit.dark.hub
		}
		if !strings.Contains(s, hub) {
			t.Errorf("%s does not use the brand teal %s", filepath.Base(p), hub)
		}
	}
}

// docs/brand holds the kit as files (scripts/brand/generate.py). The favicons
// are its mark byte for byte, the header logo is its geometry, and its colour
// file says what the tokens say.
func TestThePortalMatchesTheBrandKitFiles(t *testing.T) {
	read := func(parts ...string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(parts...))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	kitMark := read("..", "..", "docs", "brand", "graphlume-mark.svg")
	if asset(t, "favicon.svg") != kitMark {
		t.Error("internal/portal/assets/favicon.svg is not docs/brand/graphlume-mark.svg")
	}
	circles := func(s string) []string {
		var out []string
		for _, m := range regexp.MustCompile(`cx="([\d.]+)" cy="([\d.]+)" r="([\d.]+)"`).FindAllStringSubmatch(s, -1) {
			out = append(out, m[1]+","+m[2]+","+m[3])
		}
		return out
	}
	logo := regexp.MustCompile(`(?s)<svg class="logo".*?</svg>`).FindString(asset(t, "index.html"))
	if got, want := strings.Join(circles(logo), " "), strings.Join(circles(kitMark), " "); got != want {
		t.Errorf("the header logo's circles are %s; the kit's mark has %s", got, want)
	}
	colors := read("..", "..", "docs", "brand", "colors.json")
	for _, v := range []string{kit.light.hub, kit.light.ink, kit.light.accent, kit.dark.hub, kit.dark.ink} {
		if !strings.Contains(colors, `"`+v+`"`) {
			t.Errorf("docs/brand/colors.json lacks %s", v)
		}
	}
	for _, f := range []string{"mark-light", "mark-dark", "wordmark-light", "wordmark-dark", "lockup-light", "lockup-dark", "app-icon", "card-light", "card-dark"} {
		s := strings.ToLower(read("..", "..", "docs", "brand", "graphlume-"+f+".svg"))
		for _, c := range retiredAccents {
			if strings.Contains(s, c) {
				t.Errorf("docs/brand/graphlume-%s.svg uses %s, which is not the brand", f, c)
			}
		}
	}
}
