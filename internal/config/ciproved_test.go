package config

import (
	"path/filepath"
	"testing"
)

func TestCIProvedIsRecordedPerRepositoryAndLanguage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	root := t.TempDir()
	if err := RecordCIProved(path, root, "java"); err != nil {
		t.Fatal(err)
	}
	if err := RecordCIProved(path, root, "java"); err != nil {
		t.Fatal(err)
	}
	uc, err := readUserConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(uc.Accuracy.Indexers.CIProved); n != 1 {
		t.Fatalf("%d entries after recording twice, want 1", n)
	}
	cfg := Config{RepoRoot: root, IndexerCIProved: uc.Accuracy.Indexers.CIProved}
	if !cfg.CIProved("java") || cfg.CIProved("cpp") {
		t.Fatalf("CIProved(java)=%v CIProved(cpp)=%v, want true and false", cfg.CIProved("java"), cfg.CIProved("cpp"))
	}
	if (Config{RepoRoot: t.TempDir(), IndexerCIProved: cfg.IndexerCIProved}).CIProved("java") {
		t.Fatal("another repository inherited the answer")
	}
}
