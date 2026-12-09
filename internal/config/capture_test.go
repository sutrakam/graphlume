package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestCaptureUnsetCapturesEveryFamily: a repository that never mentions
// index.capture keeps every family, so upgrading drops nothing.
func TestCaptureUnsetCapturesEveryFamily(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range CaptureGroups {
		if !cfg.CaptureEnabled(g) {
			t.Errorf("group %q is off by default", g)
		}
	}
}

// TestCaptureListSelectsFamilies: a listed family is on, an unlisted one is off.
func TestCaptureListSelectsFamilies(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	repo := t.TempDir()
	writeFile(t, filepath.Join(repo, RepoConfigName), "index:\n  capture: [io]\n")
	cfg, err := Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.CaptureEnabled(CaptureIO) || cfg.CaptureEnabled(CaptureFields) {
		t.Errorf("capture [io]: io=%v fields=%v, want true/false", cfg.CaptureEnabled(CaptureIO), cfg.CaptureEnabled(CaptureFields))
	}
	writeFile(t, filepath.Join(repo, RepoConfigName), "index:\n  capture: []\n")
	cfg, err = Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CaptureEnabled(CaptureIO) || cfg.CaptureEnabled(CaptureFields) {
		t.Error("capture: [] left a family on")
	}
}

// TestCaptureUnknownGroupRefused: a typo is reported with the valid names.
func TestCaptureUnknownGroupRefused(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	repo := t.TempDir()
	writeFile(t, filepath.Join(repo, RepoConfigName), "index:\n  capture: [feilds]\n")
	_, err := Load(repo)
	if err == nil || !strings.Contains(err.Error(), "fields") {
		t.Fatalf("err = %v, want a refusal naming the valid groups", err)
	}
}
