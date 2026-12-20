package config

import (
	"strings"
)

// Translation and locale files.
//
// A file of translated strings (config/locales/en.yml, public/locales/de/
// common.json, i18n/messages_fr.properties) is written in a configuration
// format, so Declarations would read every key of it as a configuration
// setting. It is not one: no configuration lookup reads it, its keys are
// looked up by an i18n library, and there are a great many of them. On
// Humanizer, 102 locale YAML files made 72,391 of the repository's 84,625
// symbols, and every one of them was reported as a key declared and never
// read. The analyser therefore makes such a file one node (kind locale) and
// reads neither keys nor placeholder reads from it; its text stays in the
// full-text index, so search still finds each key by its words.
//
// A file is a locale file when a directory on its path is one of localeDirs
// and its own extension is a translation format, and, for the general formats
// (YAML, JSON, TOML, .properties), when a later directory or a part of its
// name is a language tag (en, de-CH, pt_BR, zh-Hans). The tag is what keeps
// ordinary configuration out: lang/go/settings.yaml or i18n/config.json is
// configuration that happens to sit in such a folder. Two exceptions need no
// tag: every YAML file under Rails' config/locales/, and the formats that are
// nothing but translations (XLIFF, .resx).
//
// Gettext catalogues (.po, .pot) hold nothing but translations, so one is a
// locale file wherever it sits (po/fr.po, locale/de/LC_MESSAGES/django.po),
// named below a locale directory when it is in one and by its whole path
// otherwise. No grammar claims them: the analyser reads them by name
// (analyze.Wants), and their version is recorded by format
// (extractver.ForFile), so an index whose catalogues an earlier build left
// unread reads them once more.

// localeDirs are the directory names that hold translations, compared
// case-insensitively (Humanizer's is src/Humanizer/Locales).
var localeDirs = map[string]bool{
	"locales": true, "locale": true, "i18n": true, "l10n": true,
	"translations": true, "lang": true,
}

// localeOnlyExts are formats that hold translations and nothing else.
var localeOnlyExts = map[string]bool{
	".xlf": true, ".xliff": true, ".resx": true,
}

// gettextExts are gettext catalogues and templates.
var gettextExts = map[string]bool{".po": true, ".pot": true}

// localeGeneralExts are configuration formats a translation is also written
// in; a file in one needs a language tag on its path.
var localeGeneralExts = map[string]bool{
	".yml": true, ".yaml": true, ".json": true, ".properties": true, ".toml": true,
}

// notLocaleNames are file names (without extension) that are configuration
// wherever they sit, so a language tag elsewhere on the path does not make
// them translations.
var notLocaleNames = map[string]bool{
	"config": true, "configuration": true, "settings": true, "package": true,
	"tsconfig": true, "jsconfig": true, "composer": true, "application": true,
	"appsettings": true, "manifest": true, "schema": true, "pubspec": true,
}

// IsLocaleFile reports whether path is a translation or locale file: one the
// analyser indexes as a single locale node instead of a configuration key per
// entry.
func IsLocaleFile(path string) bool {
	_, ok := localeOf(path)
	return ok
}

// LocaleOf reports the part of path that names a locale file's contents and
// the language tag it carries ("" when its format needs none and its path has
// none), and whether path is a locale file at all.
//
// The name is the path below the locale directory: "de-CH.yml" for
// src/Humanizer/Locales/de-CH.yml, "en/common.json" for
// public/locales/en/common.json. It tells apart the many files named
// translation.json or messages.po that one repository holds.
func LocaleOf(path string) (name, tag string, ok bool) {
	l, ok := localeOf(path)
	return l.name, l.tag, ok
}

type localeFile struct{ name, tag string }

func localeOf(path string) (localeFile, bool) {
	path = strings.ReplaceAll(path, "\\", "/")
	segs := strings.Split(path, "/")
	base := segs[len(segs)-1]
	lowerBase := strings.ToLower(base)
	dot := strings.LastIndexByte(lowerBase, '.')
	if dot <= 0 {
		return localeFile{}, false
	}
	ext, stem := lowerBase[dot:], lowerBase[:dot]
	gettext := gettextExts[ext]
	only, general := localeOnlyExts[ext] || gettext, localeGeneralExts[ext]
	if !only && !general {
		return localeFile{}, false
	}
	at := -1
	for i, s := range segs[:len(segs)-1] {
		if localeDirs[strings.ToLower(s)] {
			at = i
			break
		}
	}
	if at < 0 && !gettext {
		return localeFile{}, false
	}
	below := segs[at+1:]
	name := strings.Join(below, "/")
	tag := ""
	for _, d := range below[:len(below)-1] {
		if languageTag(strings.ToLower(d)) {
			tag = d
			break
		}
	}
	if tag == "" {
		tag = tagInName(base[:dot])
	}
	switch {
	case only:
		return localeFile{name: name, tag: tag}, true
	case (ext == ".yml" || ext == ".yaml") && at > 0 &&
		strings.EqualFold(segs[at-1], "config") && strings.EqualFold(segs[at], "locales"):
		// Rails: config/locales/devise.en.yml, config/locales/models/user.yml.
		return localeFile{name: name, tag: tag}, true
	case notLocaleNames[stem]:
		return localeFile{}, false
	case tag != "":
		return localeFile{name: name, tag: tag}, true
	}
	return localeFile{}, false
}

// LocaleKeys counts the entries of a locale file: a gettext catalogue's
// messages (its header, the entry with an empty msgid, is not one), or the
// keys Declarations reads from any other format.
func LocaleKeys(path string, src []byte) int {
	lower := strings.ToLower(path)
	if dot := strings.LastIndexByte(lower, '.'); dot < 0 || !gettextExts[lower[dot:]] {
		return len(Declarations(path, src))
	}
	lines := strings.Split(string(src), "\n")
	n := 0
	for i, l := range lines {
		rest, ok := strings.CutPrefix(strings.TrimSpace(l), "msgid ")
		if !ok {
			continue
		}
		if strings.TrimSpace(rest) == `""` {
			// An empty msgid continued on the next line is a long message;
			// followed by its msgstr it is the header.
			next := ""
			for _, m := range lines[i+1:] {
				if m = strings.TrimSpace(m); m != "" {
					next = m
					break
				}
			}
			if !strings.HasPrefix(next, `"`) {
				continue
			}
		}
		n++
	}
	return n
}

// tagInName finds a language tag in a file name without its extension: the
// whole name (de-CH), a dotted part (devise.en, messages.fr), or the part
// after the first underscore that Java resource bundles use (messages_de_CH).
// It returns the tag as written, or "".
func tagInName(stem string) string {
	if languageTag(strings.ToLower(stem)) {
		return stem
	}
	for _, part := range strings.Split(stem, ".") {
		if languageTag(strings.ToLower(part)) {
			return part
		}
		if i := strings.IndexByte(part, '_'); i > 0 && languageTag(strings.ToLower(part[i+1:])) {
			return part[i+1:]
		}
	}
	return ""
}

// languageTag reports whether s (lower case) is a BCP 47 style language tag:
// a known primary language subtag, then subtags of two to eight letters or
// digits joined by - or _ (en, de-ch, pt_br, zh-hans-cn, es-419).
func languageTag(s string) bool {
	primary, rest, more := strings.Cut(strings.ReplaceAll(s, "_", "-"), "-")
	if !languageCodes[primary] {
		return false
	}
	if !more {
		return true
	}
	for _, sub := range strings.Split(rest, "-") {
		if len(sub) < 2 || len(sub) > 8 {
			return false
		}
		for _, c := range sub {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
				return false
			}
		}
	}
	return true
}

// languageCodes are the ISO 639-1 codes, and the three-letter codes CLDR
// uses for languages without one (fil, kok, haw, yue...). A closed list, so a
// folder such as app, src or api is never read as a language.
var languageCodes = func() map[string]bool {
	m := map[string]bool{}
	for _, c := range strings.Fields(`
		aa ab ae af ak am an ar as av ay az ba be bg bh bi bm bn bo br bs ca ce ch co cr cs cu cv cy
		da de dv dz ee el en eo es et eu fa ff fi fj fo fr fy ga gd gl gn gu gv ha he hi ho hr ht hu
		hy hz ia id ie ig ii ik io is it iu ja jv ka kg ki kj kk kl km kn ko kr ks ku kv kw ky la lb
		lg li ln lo lt lu lv mg mh mi mk ml mn mr ms mt my na nb nd ne ng nl nn no nr nv ny oc oj om
		or os pa pi pl ps pt qu rm rn ro ru rw sa sc sd se sg si sk sl sm sn so sq sr ss st su sv sw
		ta te tg th ti tk tl tn to tr ts tt tw ty ug uk ur uz ve vi vo wa wo xh yi yo za zh zu
		ast brx ceb chr ckb doi dsb fil fur gsw haw hsb kab kok ksh lkt mai mni mzn nds nus sah sat
		scn smn szl tzm yue zgh`) {
		m[c] = true
	}
	return m
}()
