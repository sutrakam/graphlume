package config

import (
	"path/filepath"
	"slices"
	"testing"
)

// TestIndexerPassEnvUserConfigOnly: accuracy.indexers.pass_env in the user
// config reaches IndexerPassEnv, blanks dropped. RepoConfig has no accuracy
// section, so a repository's .graphlume.yml cannot add to what its own
// indexers are given (it is refused as an unknown field).
func TestIndexerPassEnvUserConfigOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	writeFile(t, filepath.Join(home, "config.yml"), `
accuracy:
  indexers:
    pass_env: [CORP_MIRROR, " ", PIP_INDEX_URL]
`)
	repo := t.TempDir()
	cfg, err := Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"CORP_MIRROR", "PIP_INDEX_URL"}; !slices.Equal(cfg.IndexerPassEnv, want) {
		t.Fatalf("IndexerPassEnv = %q, want %q", cfg.IndexerPassEnv, want)
	}
}
