package pipeline

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/extractver"
	"github.com/sutrakam/graphlume/pkg/model"
)

const dePO = `# German translations.
msgid ""
msgstr ""
"Content-Type: text/plain; charset=UTF-8\n"

msgid "Hello"
msgstr "Hallo"

msgid "Goodbye"
msgstr "Auf Wiedersehen"
`

// localeSymbols lists the locale nodes of path, and every other symbol's
// kind and name.
func localeSymbols(t *testing.T, h *harness, path string) (locale []model.Symbol, other []string) {
	t.Helper()
	syms, _, err := h.reg.SymbolsOfFiles(context.Background(), h.runID, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range syms {
		if s.Kind == model.KindLocale {
			locale = append(locale, s)
		} else {
			other = append(other, string(s.Kind)+" "+s.Name)
		}
	}
	return locale, other
}

// A gettext catalogue (.po, .pot) is one locale symbol, nothing else; and an
// index whose catalogue rows were written by a build that did not read them
// reads them again once, so an index updated in place holds what one built
// afresh does. Files of no language that nothing reads are not re-read.
func TestGettextCatalogueIsOneLocaleSymbol(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{
		"a.go":                            "package p\n\nfunc A() {}\n",
		"locale/de/LC_MESSAGES/django.po": dePO,
		"po/messages.pot":                 strings.ReplaceAll(dePO, "Hallo", ""),
		"notes.zzq":                       "no language reads this\n",
	})
	for path, wantName := range map[string]string{
		"locale/de/LC_MESSAGES/django.po": "de/LC_MESSAGES/django.po",
		"po/messages.pot":                 "po/messages.pot",
	} {
		loc, other := localeSymbols(t, h, path)
		if len(loc) != 1 || len(other) != 0 {
			t.Fatalf("%s: locale %+v, other %v; want one locale symbol and nothing else", path, loc, other)
		}
		if loc[0].Name != wantName || !strings.Contains(loc[0].Signature, "2 keys") {
			t.Errorf("%s: name %q signature %q, want %q with 2 keys", path, loc[0].Name, loc[0].Signature, wantName)
		}
	}

	changes, err := diffAgainst(ctx, h.reg, h.runID, h.walker, harnessBuild, harnessBuild, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		if c.Kind != ChangeSame {
			t.Fatalf("%s is %s right after the index", c.Path, c.Kind)
		}
	}

	// As an earlier build left them: no symbol, the version of a file of no
	// language.
	old := extractver.Of("")
	if _, err := h.db.ExecContext(ctx, `UPDATE files SET extractor_version = ? WHERE path IN ('locale/de/LC_MESSAGES/django.po', 'notes.zzq')`, old); err != nil {
		t.Fatal(err)
	}
	changes, err = diffAgainst(ctx, h.reg, h.runID, h.walker, harnessBuild, harnessBuild, 0)
	if err != nil {
		t.Fatal(err)
	}
	var dirty []string
	for _, c := range changes {
		if c.Kind != ChangeSame {
			dirty = append(dirty, c.Path+" "+string(c.Kind))
		}
	}
	if strings.Join(dirty, ",") != "locale/de/LC_MESSAGES/django.po "+string(ChangeModified) {
		t.Errorf("dirty = %v, want only the catalogue a build that did not read it recorded", dirty)
	}

	// Read again, it records the catalogue's own version and the same node.
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{RunningAs: harnessBuild}); err != nil {
		t.Fatal(err)
	}
	var version string
	if err := h.db.QueryRowContext(ctx, `SELECT extractor_version FROM files WHERE path = 'locale/de/LC_MESSAGES/django.po'`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != extractver.ForFile("", "x.po") || version == old {
		t.Errorf("catalogue version after the refresh = %q, want %q", version, extractver.ForFile("", "x.po"))
	}
	if loc, other := localeSymbols(t, h, "locale/de/LC_MESSAGES/django.po"); len(loc) != 1 || len(other) != 0 {
		t.Errorf("after the refresh: locale %+v, other %v; want one locale symbol", loc, other)
	}
	changes, err = diffAgainst(ctx, h.reg, h.runID, h.walker, harnessBuild, harnessBuild, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		if c.Kind != ChangeSame {
			t.Errorf("%s is %s after the refresh", c.Path, c.Kind)
		}
	}
}
