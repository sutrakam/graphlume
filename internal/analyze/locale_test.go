package analyze

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

const railsLocale = `en:
  users:
    show:
      title: "Profile of %{name}"
      password_hint: "At least ${min} characters"
    index:
      title: "Users"
`

// TestLocaleFileIsOneSymbol: a translation file is one locale node, not a
// configuration key per entry, and no placeholder in it is a configuration
// read.
func TestLocaleFileIsOneSymbol(t *testing.T) {
	res := File("config/locales/en.yml", []byte(railsLocale), nil)
	if len(res.Symbols) != 1 {
		t.Fatalf("got %d symbols, want the one locale node: %+v", len(res.Symbols), res.Symbols)
	}
	s := res.Symbols[0]
	if s.Kind != model.KindLocale || s.Name != "en.yml" || s.FQN != "locale:config/locales/en.yml" {
		t.Errorf("node = %s %q %q, want locale \"en.yml\" \"locale:config/locales/en.yml\"", s.Kind, s.Name, s.FQN)
	}
	// en, en.users, en.users.show, two leaves, en.users.index, one leaf.
	if s.Signature != "locale file (en): 7 keys" {
		t.Errorf("signature = %q, want %q", s.Signature, "locale file (en): 7 keys")
	}
	if s.Range.Start.Line != 1 || s.Range.End.Line != 7 {
		t.Errorf("range = %d-%d, want 1-7", s.Range.Start.Line, s.Range.End.Line)
	}
	if len(res.ConfigReads) != 0 {
		t.Errorf("a locale file read configuration: %+v", res.ConfigReads)
	}

	// Humanizer's layout, and an XLIFF catalogue, which holds no keys the
	// configuration reader counts. XML has no definition query, so the file
	// is read only because the analyser wants it.
	res = File("src/Humanizer/Locales/de-CH.yml", []byte("locale: 'de-CH'\nnumber:\n  words: x\n"), nil)
	if len(res.Symbols) != 1 || res.Symbols[0].Signature != "locale file (de-CH): 3 keys" {
		t.Errorf("Humanizer locale: %+v", res.Symbols)
	}
	res = File("src/locale/de/messages.xlf", []byte("<xliff><trans-unit id=\"greet\"/></xliff>\n"), nil)
	if len(res.Symbols) != 1 || res.Symbols[0].Signature != "locale file (de)" || res.Symbols[0].Name != "de/messages.xlf" {
		t.Errorf("XLIFF catalogue: %+v", res.Symbols)
	}
	if !Wants("src/locale/de/messages.xlf") {
		t.Error("an XLIFF catalogue under a locale directory is not read, so it has no node")
	}
}

// TestOrdinaryConfigurationKeepsItsKeys: configuration, including a file
// that sits in a translations folder without a language tag, still declares
// a key per entry and reads its placeholders.
func TestOrdinaryConfigurationKeepsItsKeys(t *testing.T) {
	for _, path := range []string{"config/application.yml", "i18n/config.yml", "lang/go/settings.yaml"} {
		res := File(path, []byte("database:\n  host: db\n  url: \"${DATABASE_URL}\"\n"), nil)
		var keys []string
		for _, s := range res.Symbols {
			if s.Kind == model.KindLocale {
				t.Errorf("%s: ordinary configuration became a locale node", path)
			}
			if s.Kind == model.KindConfiguration {
				keys = append(keys, s.Name)
			}
		}
		if got := strings.Join(keys, ","); got != "database,database.host,database.url" {
			t.Errorf("%s: configuration keys = %q, want database,database.host,database.url", path, got)
		}
		if len(res.ConfigReads) != 1 || res.ConfigReads[0].Key != "DATABASE_URL" {
			t.Errorf("%s: placeholder read = %+v, want DATABASE_URL", path, res.ConfigReads)
		}
	}
}

// TestGettextCatalogueIsOneSymbol: a .po or .pot catalogue is one locale
// node wherever it sits, named below a locale directory when it is in one,
// its entries counted without the header.
func TestGettextCatalogueIsOneSymbol(t *testing.T) {
	// The header, a message, a message on several lines, a plural, and an
	// obsolete entry (#~), which is a comment.
	po, err := os.ReadFile(filepath.Join("testdata", "gettext", "fr.po"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, name, sig string }{
		{"locale/fr/LC_MESSAGES/django.po", "fr/LC_MESSAGES/django.po", "locale file (fr): 3 keys"},
		{"po/fr.po", "po/fr.po", "locale file (fr): 3 keys"},
		{"fr.po", "fr.po", "locale file (fr): 3 keys"},
		{"po/messages.pot", "po/messages.pot", "locale file: 3 keys"},
	} {
		if !Wants(tc.path) {
			t.Errorf("%s: a gettext catalogue is not read", tc.path)
		}
		res := File(tc.path, po, nil)
		if len(res.Symbols) != 1 {
			t.Fatalf("%s: got %d symbols, want the one locale node: %+v", tc.path, len(res.Symbols), res.Symbols)
		}
		s := res.Symbols[0]
		if s.Kind != model.KindLocale || s.Name != tc.name || s.Signature != tc.sig {
			t.Errorf("%s: node = %s %q %q, want locale %q %q", tc.path, s.Kind, s.Name, s.Signature, tc.name, tc.sig)
		}
		if len(res.ConfigReads) != 0 {
			t.Errorf("%s: a catalogue read configuration: %+v", tc.path, res.ConfigReads)
		}
	}
}
