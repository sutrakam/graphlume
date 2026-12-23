package config

import "testing"

// TestLocaleFilesAreRecognisedByPath: a translation file is told from
// configuration by its directory, its format and a language tag, and
// ordinary configuration that sits beside translations stays configuration.
func TestLocaleFilesAreRecognisedByPath(t *testing.T) {
	for _, c := range []struct {
		path      string
		want      bool
		name, tag string
	}{
		// Humanizer, the repository that motivated this.
		{"src/Humanizer/Locales/de-CH.yml", true, "de-CH.yml", "de-CH"},
		{"src/Humanizer/Locales/kok.yml", true, "kok.yml", "kok"},
		{"src/Humanizer/Locales/fil.yml", true, "fil.yml", "fil"},
		// Rails: every YAML file under config/locales, tagged or not.
		{"config/locales/en.yml", true, "en.yml", "en"},
		{"config/locales/devise.en.yml", true, "devise.en.yml", "en"},
		{"config/locales/models/user.yml", true, "models/user.yml", ""},
		// i18next, vue-i18n, Hugo, Symfony, Java resource bundles.
		{"public/locales/en/translation.json", true, "en/translation.json", "en"},
		{"src/i18n/pt_BR.json", true, "pt_BR.json", "pt_BR"},
		{"i18n/en.toml", true, "en.toml", "en"},
		{"translations/messages.fr.yaml", true, "messages.fr.yaml", "fr"},
		{"src/main/resources/i18n/messages_de_CH.properties", true, "messages_de_CH.properties", "de_CH"},
		{"lang/zh-Hans/strings.json", true, "zh-Hans/strings.json", "zh-Hans"},
		{"l10n/es-419.json", true, "es-419.json", "es-419"},
		// Formats that hold nothing but translations need no tag.
		{"src/locale/messages.xlf", true, "messages.xlf", ""},
		{"App/Lang/Strings.resx", true, "Strings.resx", ""},

		// Ordinary configuration, including some that sits in such a folder.
		{"config/application.yml", false, "", ""},
		{"config/database.yml", false, "", ""},
		{"appsettings.json", false, "", ""},
		{"i18n/config.json", false, "", ""},
		{"locales/en/settings.json", false, "", ""},
		{"lang/go/settings.yaml", false, "", ""},
		{"locales/index.json", false, "", ""},
		{"i18n/crowdin.yml", false, "", ""},
		{".github/workflows/lang.yml", false, "", ""},
		{"deploy/locale.yaml", false, "", ""},
		{"src/language/en.yml", false, "", ""},
		{"locales/en.ts", false, "", ""},
		{"locales/README.md", false, "", ""},
		{"en.yml", false, "", ""},
		{"lang/app/api.json", false, "", ""},
		// Gettext catalogues are locale files wherever they sit.
		{"locale/de/LC_MESSAGES/django.po", true, "de/LC_MESSAGES/django.po", "de"},
		{"po/pt_BR.po", true, "po/pt_BR.po", "pt_BR"},
		{"messages.pot", true, "messages.pot", ""},
		{"src/app.pot.go", false, "", ""},
	} {
		name, tag, ok := LocaleOf(c.path)
		if ok != c.want || name != c.name || tag != c.tag {
			t.Errorf("LocaleOf(%q) = (%q, %q, %v), want (%q, %q, %v)", c.path, name, tag, ok, c.name, c.tag, c.want)
		}
		if IsLocaleFile(c.path) != c.want {
			t.Errorf("IsLocaleFile(%q) = %v, want %v", c.path, !c.want, c.want)
		}
	}
}

func TestLanguageTags(t *testing.T) {
	for s, want := range map[string]bool{
		"en": true, "de-ch": true, "pt_br": true, "zh-hans-cn": true, "es-419": true, "kok": true,
		"app": false, "src": false, "api": false, "go": false, "e": false, "en-": false, "en-x": false,
		"en-us!": false, "": false,
	} {
		if got := languageTag(s); got != want {
			t.Errorf("languageTag(%q) = %v, want %v", s, got, want)
		}
	}
}
