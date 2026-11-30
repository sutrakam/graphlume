package portal

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The logo has one mark and one colour everywhere (audit 2026-11-30): the
// portal's --brand, --brand-on and --brand-soft in every theme block, the
// portal favicon drawn in them, Studio's favicon the same file byte for byte,
// Studio's --logo-1 and --logo-2, and Studio's page linking the favicon. A
// value changed in one place and not the others is a second brand.
func TestOneBrandColourEverywhere(t *testing.T) {
	css := asset(t, "app.css")
	token := func(name string) string {
		t.Helper()
		all := regexp.MustCompile(`--`+name+`:\s*(#[0-9a-fA-F]{6})`).FindAllStringSubmatch(css, -1)
		if len(all) != 3 {
			t.Fatalf("app.css defines --%s %d times; want 3 (light and both dark blocks)", name, len(all))
		}
		v := strings.ToLower(all[0][1])
		for _, m := range all[1:] {
			if strings.ToLower(m[1]) != v {
				t.Errorf("--%s is %s in one theme and %s in another; the logo keeps one colour in both", name, v, m[1])
			}
		}
		return v
	}
	brand, on, soft := token("brand"), token("brand-on"), token("brand-soft")

	fav := asset(t, "favicon.svg")
	lower := strings.ToLower(fav)
	for _, want := range []string{`<rect x="1" y="1" width="30" height="30" rx="8" fill="` + brand + `"`, `stroke="` + on + `"`, `fill="` + soft + `"`} {
		if !strings.Contains(lower, strings.ToLower(want)) {
			t.Errorf("internal/portal/assets/favicon.svg lacks %s", want)
		}
	}

	studio := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("..", "studio", "assets", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if !bytes.Equal([]byte(fav), studio("favicon.svg")) {
		t.Error("internal/studio/assets/favicon.svg differs from the portal's; they are one mark")
	}
	tokens := string(studio("tokens.css"))
	for _, name := range []string{"logo-1", "logo-2"} {
		m := regexp.MustCompile(`--` + name + `:\s*(#[0-9a-fA-F]{6})`).FindStringSubmatch(tokens)
		if m == nil || strings.ToLower(m[1]) != brand {
			t.Errorf("internal/studio/assets/tokens.css --%s = %v; want %s (--brand in app.css)", name, m, brand)
		}
	}
	if !regexp.MustCompile(`<link rel="icon" href="favicon\.svg"`).Match(studio("index.html")) {
		t.Error("internal/studio/assets/index.html does not link favicon.svg")
	}
}
