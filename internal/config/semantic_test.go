package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testModel = "blink-code-16m-int8"
	testSHA   = "80c31de83d69bb246dbe03d0af4cab38a87e30173530b6011ba2cfce76c7f136"
)

// Consent is read from the user config, with the default symbol cap.
func TestUserConfigSemanticConsentIsRead(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	writeFile(t, filepath.Join(home, "config.yml"),
		"semantic:\n  enabled: true\n  model: "+testModel+"\n  consented_sha256: "+testSHA+"\n")
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := cfg.Semantic
	if !s.Enabled || s.Model != testModel || s.ConsentedSHA256 != testSHA || s.MaxSymbols != DefaultSemanticMaxSymbols {
		t.Errorf("Semantic = %+v", s)
	}
	if !s.Covers(testModel, strings.ToUpper(testSHA)) {
		t.Error("consent does not cover the model it names")
	}
	if len(cfg.Warnings) != 0 {
		t.Errorf("warnings with no repository config: %v", cfg.Warnings)
	}

	writeFile(t, filepath.Join(home, "config.yml"), "semantic:\n  max_symbols: 1200\n")
	cfg, err = Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Semantic.Enabled || cfg.Semantic.MaxSymbols != 1200 {
		t.Errorf("Semantic = %+v", cfg.Semantic)
	}

	// A cap that is not positive is a semantic-only problem: the config
	// loads (index and lexical search must not fail on it), and CapProblem
	// names the value written. 0 is refused like -1, not read as "omitted".
	for _, v := range []string{"-1", "0"} {
		writeFile(t, filepath.Join(home, "config.yml"), "semantic:\n  max_symbols: "+v+"\n")
		cfg, err := Load(t.TempDir())
		if err != nil {
			t.Fatalf("max_symbols %s fails the whole config: %v", v, err)
		}
		if p := cfg.Semantic.CapProblem(); !strings.Contains(p, "max_symbols is "+v) || !strings.Contains(p, "positive") {
			t.Errorf("max_symbols %s: CapProblem = %q", v, p)
		}
		c, err := ReadSemanticConsent(filepath.Join(home, "config.yml"))
		if err != nil || c.CapProblem() == "" {
			t.Errorf("ReadSemanticConsent with max_symbols %s = %+v, %v", v, c, err)
		}
	}
	writeFile(t, filepath.Join(home, "config.yml"), "semantic:\n  enabled: false\n")
	if cfg, err := Load(t.TempDir()); err != nil || cfg.Semantic.MaxSymbols != DefaultSemanticMaxSymbols || cfg.Semantic.CapProblem() != "" {
		t.Errorf("an omitted max_symbols: %+v, %v", cfg.Semantic, err)
	}
}

// Defaults: off, nothing consented.
func TestSemanticIsOffByDefault(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Semantic.Enabled || cfg.Semantic.Covers(testModel, testSHA) {
		t.Errorf("semantic is on with no config: %+v", cfg.Semantic)
	}
}

// TestRepoConfigCannotEnableSemantic: a cloned repository's semantic: key
// is ignored with one warning; it neither enables nor disables anything, and
// it is not a parse error.
func TestRepoConfigCannotEnableSemantic(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	repo := t.TempDir()
	writeFile(t, filepath.Join(repo, RepoConfigName),
		"project:\n  name: x\nsemantic:\n  enabled: true\n  model: "+testModel+"\n  consented_sha256: "+testSHA+"\n  max_symbols: 5\n")
	cfg, err := Load(repo)
	if err != nil {
		t.Fatalf("a semantic: key in the repository config is an error: %v", err)
	}
	if cfg.Semantic.Enabled || cfg.Semantic.Covers(testModel, testSHA) || cfg.Semantic.MaxSymbols != DefaultSemanticMaxSymbols {
		t.Errorf("the repository config changed semantic settings: %+v", cfg.Semantic)
	}
	if len(cfg.Warnings) != 1 || !strings.Contains(cfg.Warnings[0], "semantic") || !strings.Contains(cfg.Warnings[0], RepoConfigName) {
		t.Errorf("Warnings = %q, want one naming %s and semantic", cfg.Warnings, RepoConfigName)
	}

	// Nor can it switch off what the user enabled.
	writeFile(t, filepath.Join(home, "config.yml"),
		"semantic:\n  enabled: true\n  model: "+testModel+"\n  consented_sha256: "+testSHA+"\n")
	writeFile(t, filepath.Join(repo, RepoConfigName), "semantic:\n  enabled: false\n")
	cfg, err = Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Semantic.Covers(testModel, testSHA) || len(cfg.Warnings) != 1 {
		t.Errorf("Semantic = %+v, warnings %q", cfg.Semantic, cfg.Warnings)
	}
}

// TestPinnedShaChangeIsNotCovered: consent is for one asset; a new pinned
// SHA-256 or another model needs new consent.
func TestPinnedShaChangeIsNotCovered(t *testing.T) {
	c := SemanticConsent{Enabled: true, Model: testModel, ConsentedSHA256: testSHA}
	if !c.Covers(testModel, testSHA) {
		t.Fatal("consent does not cover its own asset")
	}
	other := strings.Repeat("0", 64)
	for name, ok := range map[string]bool{
		"new sha":     c.Covers(testModel, other),
		"other model": c.Covers("blink-8m-int8", testSHA),
		"empty pin":   c.Covers(testModel, ""),
		"disabled":    SemanticConsent{Model: testModel, ConsentedSHA256: testSHA}.Covers(testModel, testSHA),
		"no sha":      SemanticConsent{Enabled: true, Model: testModel}.Covers(testModel, ""),
	} {
		if ok {
			t.Errorf("%s: covered", name)
		}
	}
}

// Recording consent edits only the semantic block of the user config,
// keeps comments, other keys and max_symbols, and Clear undoes it.
func TestRecordAndClearSemanticConsent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	path := filepath.Join(home, "config.yml")
	writeFile(t, path, "# mine\naccuracy:\n  mode: auto # keep\nsemantic:\n  max_symbols: 4000\n  enabled: false\n")
	if err := RecordSemanticConsent(path, testModel, testSHA); err != nil {
		t.Fatal(err)
	}
	if err := RecordSemanticConsent(path, testModel, testSHA); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	for _, want := range []string{"# mine", "# keep", "mode: auto", "max_symbols: 4000", "enabled: true", "model: " + testModel, "consented_sha256: " + testSHA} {
		if !strings.Contains(string(b), want) {
			t.Errorf("config lacks %q:\n%s", want, b)
		}
	}
	if strings.Count(string(b), "consented_sha256") != 1 || strings.Count(string(b), "semantic:") != 1 {
		t.Errorf("recording twice duplicated keys:\n%s", b)
	}
	got, err := ReadSemanticConsent(path)
	if err != nil || !got.Covers(testModel, testSHA) || got.MaxSymbols != 4000 {
		t.Fatalf("ReadSemanticConsent = %+v, %v", got, err)
	}
	cfg, err := Load(t.TempDir())
	if err != nil || !cfg.Semantic.Covers(testModel, testSHA) {
		t.Fatalf("Load after recording: %+v, %v", cfg.Semantic, err)
	}

	if err := ClearSemanticConsent(path); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if strings.Contains(string(b), "consented_sha256") || strings.Contains(string(b), "enabled: true") || !strings.Contains(string(b), "max_symbols: 4000") {
		t.Errorf("after clearing:\n%s", b)
	}
	got, err = ReadSemanticConsent(path)
	if err != nil || got.Enabled || got.Covers(testModel, testSHA) {
		t.Errorf("after clearing: %+v, %v", got, err)
	}
}

// With no user config, reading is the zero consent and clearing is a no-op
// that creates nothing; recording creates a private file.
func TestSemanticConsentWithoutAUserConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.yml")
	if c, err := ReadSemanticConsent(path); err != nil || c.Enabled {
		t.Errorf("ReadSemanticConsent of a missing file = %+v, %v", c, err)
	}
	if err := ClearSemanticConsent(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("clearing consent created a config file")
	}
	if err := RecordSemanticConsent(path, testModel, testSHA); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("recorded config: %v, mode %v", err, fi)
	}
	if err := RecordSemanticConsent(path, "", testSHA); err == nil {
		t.Error("consent without a model id was recorded")
	}
}

// TestSemanticExperimentalContextIsOffByDefault: context packs seed from
// semantic search only when the user config opts in.
func TestSemanticExperimentalContextIsOffByDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	writeFile(t, filepath.Join(home, "config.yml"), "semantic:\n  enabled: true\n")
	cfg, err := Load(t.TempDir())
	if err != nil || cfg.Semantic.ExperimentalContext {
		t.Fatalf("default: %+v, %v", cfg.Semantic, err)
	}
	writeFile(t, filepath.Join(home, "config.yml"), "semantic:\n  enabled: true\n  experimental_context: true\n")
	if cfg, err := Load(t.TempDir()); err != nil || !cfg.Semantic.ExperimentalContext {
		t.Fatalf("opted in: %+v, %v", cfg.Semantic, err)
	}
}

// TestSemanticDeclineIsRememberedUntilConsent: a no is kept for the asset
// it was given to, and recording consent forgets it.
func TestSemanticDeclineIsRememberedUntilConsent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	writeFile(t, path, "# mine\nsemantic:\n  max_symbols: 4000\n")
	if err := RememberSemanticDeclined(path, strings.ToUpper(testSHA)); err != nil {
		t.Fatal(err)
	}
	c, err := ReadSemanticConsent(path)
	if err != nil || !c.Declined(testSHA) || c.Declined("other") || c.MaxSymbols != 4000 {
		t.Fatalf("after a no: %+v, %v", c, err)
	}
	if err := RecordSemanticConsent(path, testModel, testSHA); err != nil {
		t.Fatal(err)
	}
	c, err = ReadSemanticConsent(path)
	if err != nil || c.Declined(testSHA) || !c.Covers(testModel, testSHA) {
		t.Fatalf("after consent: %+v, %v", c, err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "# mine") {
		t.Errorf("the comment was lost:\n%s", raw)
	}
}
