package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLocaleKeysAreFoundBySearch: on a Rails-shaped repository, the locale
// file is one locale symbol and no configuration key; a key the code looks up
// with t() is found by search in both the code and the translation file; a
// symbol lookup of the key says where its words are instead of leaving a bare
// miss; ordinary configuration and Markdown headings are as before; and no
// locale key is reported as configuration declared and never read.
func TestLocaleKeysAreFoundBySearch(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	for path, body := range map[string]string{
		"config/locales/en.yml": "en:\n  users:\n    show:\n      title: \"Profile of %{name}\"\n",
		"app/controllers/users_controller.rb": "class UsersController < ApplicationController\n" +
			"  def show\n    @title = t('users.show.title', name: 'x')\n  end\nend\n",
		"config/application.yml": "storage:\n  bucket: uploads\n",
		"docs/locales/guide.md":  "# Translating\n\n## Adding a language\n\nCopy en.yml.\n",
	} {
		p := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	reg, g, run, cfg := sweepIndex(t, root)
	sess, _ := sweepConnect(t, reg, g, cfg)

	items := func(args map[string]any) []Item {
		t.Helper()
		res := callTool(t, sess, "symbol", args)
		if res.IsError {
			t.Fatalf("symbol %v: %s", args, resultText(res))
		}
		return structured(t, res.StructuredContent).Items
	}
	locale := items(map[string]any{"kind": "locale"})
	if len(locale) != 1 || locale[0].Path != "config/locales/en.yml" || locale[0].Name != "en.yml" {
		t.Fatalf("locale symbols = %+v, want the one for config/locales/en.yml", locale)
	}
	if got := items(map[string]any{"kind": "configuration", "within": "config/locales"}); len(got) != 0 {
		t.Errorf("the locale file still declares configuration keys: %+v", got)
	}
	if got := items(map[string]any{"name": "storage.bucket"}); len(got) != 1 || got[0].Kind != "configuration" {
		t.Errorf("ordinary configuration lost its key: %+v", got)
	}
	if got := items(map[string]any{"kind": "heading", "within": "docs/locales"}); len(got) != 2 {
		t.Errorf("Markdown headings beside translations = %+v, want both", got)
	}

	// The key's definition and its use, by search.
	res := callTool(t, sess, "search", map[string]any{"query": "users show title"})
	paths := map[string]bool{}
	for _, it := range structured(t, res.StructuredContent).Items {
		paths[it.Path] = true
	}
	if !paths["config/locales/en.yml"] || !paths["app/controllers/users_controller.rb"] {
		t.Errorf("search for the key's words found %v, want the locale file and the controller", paths)
	}

	// A symbol lookup of the key, as code writes it, is a miss that says where.
	res = callTool(t, sess, "symbol", map[string]any{"name": "users.show.title"})
	notes := strings.Join(structured(t, res.StructuredContent).Notes, "\n")
	if !strings.Contains(notes, "config/locales/en.yml") || !strings.Contains(notes, "kind locale") ||
		!strings.Contains(notes, `"users show title"`) {
		t.Errorf("the miss does not point at the locale file:\n%s", notes)
	}
	// A miss that is no locale key carries no such note.
	res = callTool(t, sess, "symbol", map[string]any{"name": "billing.retry.limit"})
	if notes := strings.Join(structured(t, res.StructuredContent).Notes, "\n"); strings.Contains(notes, "kind locale") {
		t.Errorf("a miss with no locale file behind it names one:\n%s", notes)
	}

	report, err := reg.ConfigReport(context.Background(), run)
	if err != nil {
		t.Fatal(err)
	}
	var bucket bool
	for _, k := range report {
		if strings.HasPrefix(k.FilePath, "config/locales/") {
			t.Errorf("a locale key is reported as configuration: %+v", k)
		}
		bucket = bucket || k.Name == "storage.bucket"
	}
	if !bucket {
		t.Errorf("the configuration report lost storage.bucket: %+v", report)
	}
}
