package pipeline

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/extractver"
	"github.com/sutrakam/graphlume/internal/langdetect"
)

// matching lists the files whose stored text holds the words of query.
func matching(t *testing.T, h *harness, query string) string {
	t.Helper()
	hits, err := h.reg.SearchFiles(context.Background(), query, 20)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, m := range hits {
		paths = append(paths, m.Path)
	}
	return strings.Join(paths, ",")
}

// A small text file of no known language is found by its words, declares
// nothing, and is stored as every other file is: with credentials masked, and
// not at all when its name says it holds one. An update stores the same.
func TestPlainTextIsSearchableAndRedacted(t *testing.T) {
	key := "AKIA" + "Q3EGRJ5WXTMDLZ7P"
	note := func(word string) string {
		return "The " + word + " job runs nightly.\naws_access_key_id = " + key + "\n"
	}
	h := newHarness(t, map[string]string{
		"a.go":                "package p\n\nfunc A() {}\n",
		"docs/runbook.txt":    note("fullbuildword"),
		"Procfile":            "web: serve --fullbuildproc\n",
		"db_password.txt":     "fullbuildsecret words\n",
		"secrets/readme.txt":  "fullbuildsecret words\n",
		"vault/db.txt":        "fullbuildsecret words\n",
		"requirements-ci.txt": "fullbuildreq==1.0\n",
	})
	h.write("docs/later.txt", note("updatedword"))
	h.write("api_token", "updatedsecret words\n")
	h.sync()

	for query, want := range map[string]string{
		"fullbuildword": "docs/runbook.txt", "updatedword": "docs/later.txt", "fullbuildproc": "Procfile",
		"fullbuildreq": "requirements-ci.txt", "fullbuildsecret": "", "updatedsecret": "",
	} {
		if got := matching(t, h, query); got != want {
			t.Errorf("search %s = %q, want %q", query, got, want)
		}
	}
	if got := matching(t, h, key); got != "" {
		t.Errorf("a credential in a text file is searchable in %s", got)
	}
	for name, file := range h.symbolNames() {
		if file != "a.go" && file != "requirements-ci.txt" {
			t.Errorf("%s declares %s, want no symbol from plain text", file, name)
		}
	}
}

// Files an earlier build recorded with no language, or under the language their
// extension used to have, are read again once by an update; after it nothing is
// left to read, and a binary was never read again.
func TestAnOlderIndexDetectsItsFilesAgainOnce(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{
		"notes.txt":     "words worth finding\n",
		"web/site.conf": "server {\n  listen 80;\n}\n",
		"logo.png":      "\x89PNG\x00\x00",
		"samples.dat":   "12.5 88.1 90.25\n",
	})
	if _, err := h.db.ExecContext(ctx, `UPDATE files SET extractor_version = '15.0', language = '',
		parse_error = 'no grammar for this file type' WHERE path <> 'web/site.conf'`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.ExecContext(ctx, `UPDATE files SET extractor_version = '15.0', language = 'hyprlang'
		WHERE path = 'web/site.conf'`); err != nil {
		t.Fatal(err)
	}
	// The walk's own record of the binary, which no version applies to.
	if _, err := h.db.ExecContext(ctx, `UPDATE files SET parse_error = 'binary' WHERE path = 'logo.png'`); err != nil {
		t.Fatal(err)
	}
	dirty := func() string {
		t.Helper()
		changes, err := diffAgainst(ctx, h.reg, h.runID, h.walker, harnessBuild, harnessBuild, 0)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range changes {
			if c.Kind != ChangeSame {
				out = append(out, filepath.ToSlash(c.Path))
			}
		}
		return strings.Join(out, ",")
	}
	if got := dirty(); got != "notes.txt,samples.dat,web/site.conf" {
		t.Errorf("to read again = %q, want the text, the data and the configuration, not the binary", got)
	}
	h.sync()
	for path, want := range map[string]string{"notes.txt": langdetect.PlainText, "web/site.conf": "nginx", "samples.dat": ""} {
		var lang, version string
		if err := h.db.QueryRowContext(ctx, `SELECT language, extractor_version FROM files WHERE path = ?`, path).Scan(&lang, &version); err != nil {
			t.Fatal(err)
		}
		if lang != want || version != extractver.ForFile(want, path) {
			t.Errorf("%s = %q at version %q, want %q at %q", path, lang, version, want, extractver.ForFile(want, path))
		}
	}
	if got := dirty(); got != "" {
		t.Errorf("still to read after the update: %s", got)
	}
}
