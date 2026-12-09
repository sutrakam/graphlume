package cli

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// TestDoctorReportsStaleRepoBuildConsent: a consent recorded without a
// repository identity is reported, with what GraphLume does about it.
func TestDoctorReportsStaleRepoBuildConsent(t *testing.T) {
	parallelTest(t)
	cfg := config.Defaults()
	cfg.RepoRoot = t.TempDir()
	if _, ok := repoBuildConsentCheck(cfg); ok {
		t.Fatal("a check was reported with no recorded consent")
	}
	cfg.IndexerRepoBuilds = []config.RepoBuild{{Path: cfg.RepoRoot, Languages: []string{"java"}}}
	c, ok := repoBuildConsentCheck(cfg)
	if !ok || c.Status != "warn" || !strings.Contains(c.Detail, "java") || c.Remedy == "" {
		t.Errorf("check = %+v (reported %v), want a warning naming java with a remedy", c, ok)
	}
	cfg.IndexerRepoBuilds = []config.RepoBuild{config.NewRepoBuild(cfg.RepoRoot, "java")}
	if c, ok := repoBuildConsentCheck(cfg); ok {
		t.Errorf("a consent that applies was reported: %+v", c)
	}
}
