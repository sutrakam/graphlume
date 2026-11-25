package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// A declined offer is added to the user config without losing the user's
// comments or keys, is read back by Load, and is forgotten by ForgetDeclined.
func TestRememberAndForgetDeclined(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	path := filepath.Join(home, "config.yml")
	orig := "# my settings\naccuracy:\n  mode: auto # keep\n  indexers:\n    provision: prompt\n"
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"toolchain:dotnet", "indexer:scip-python", "toolchain:dotnet"} {
		if err := RememberDeclined(path, k); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(path)
	for _, want := range []string{"# my settings", "# keep", "provision: prompt", "- toolchain:dotnet", "- indexer:scip-python"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("config lacks %q:\n%s", want, b)
		}
	}
	if strings.Count(string(b), "toolchain:dotnet") != 1 {
		t.Errorf("a key was remembered twice:\n%s", b)
	}
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(cfg.IndexerDeclined, ",") != "toolchain:dotnet,indexer:scip-python" {
		t.Errorf("IndexerDeclined = %v", cfg.IndexerDeclined)
	}
	n, err := ForgetDeclined(path)
	if err != nil || n != 2 {
		t.Fatalf("ForgetDeclined = %d, %v", n, err)
	}
	b, _ = os.ReadFile(path)
	if strings.Contains(string(b), "declined") || !strings.Contains(string(b), "provision: prompt") {
		t.Errorf("after forgetting:\n%s", b)
	}
}

// With no user config at all, remembering creates it, private to the user.
func TestRememberDeclinedCreatesConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.yml")
	if err := RememberDeclined(path, "toolchain:node"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
	if n, err := ForgetDeclined(filepath.Join(t.TempDir(), "absent.yml")); n != 0 || err != nil {
		t.Errorf("forgetting a missing file: %d, %v", n, err)
	}
}

// TestAddContainerLanguageIsRemembered: accepting Java in a container is kept
// in the user config, read back as IndexerContainers, and added only once.
func TestAddContainerLanguageIsRemembered(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := AddContainerLanguage(path, "java"); err != nil {
		t.Fatal(err)
	}
	if err := AddContainerLanguage(path, "java"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), "java"); n != 1 {
		t.Errorf("java written %d times:\n%s", n, b)
	}
	var uc UserConfig
	if err := yaml.Unmarshal(b, &uc); err != nil {
		t.Fatal(err)
	}
	cfg := Defaults()
	applyUser(&cfg, uc)
	if len(cfg.IndexerContainers) != 1 || cfg.IndexerContainers[0] != "java" {
		t.Errorf("IndexerContainers = %v", cfg.IndexerContainers)
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("a config with containers: [java] is invalid: %v", err)
	}
	cfg.IndexerContainers = []string{"cobol"}
	if err := cfg.Validate(); err == nil {
		t.Error("containers: [cobol] was accepted")
	}
}

// TestAllowRepoBuildIsPerRepository: the yes to running a repository's build
// is kept for that repository and language only, found again through a
// symbolic link, and written once.
func TestAllowRepoBuildIsPerRepository(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	repo := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Skip("no symbolic links here")
	}
	for i := 0; i < 2; i++ {
		if err := AllowRepoBuild(path, repo, "java"); err != nil {
			t.Fatal(err)
		}
	}
	uc, err := readUserConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(uc.Accuracy.Indexers.RepoBuilds); n != 1 {
		t.Fatalf("%d entries, want 1", n)
	}
	cfg := Defaults()
	applyUser(&cfg, uc)
	cfg.RepoRoot = link
	if !cfg.RepoBuildAllowed("java") {
		t.Error("not allowed through a symbolic link to the repository")
	}
	if cfg.RepoBuildAllowed("cpp") {
		t.Error("the yes for Java was applied to C++")
	}
	cfg.RepoRoot = t.TempDir()
	if cfg.RepoBuildAllowed("java") {
		t.Error("the yes was applied to another repository")
	}
}
