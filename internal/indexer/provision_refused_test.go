package indexer

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

// A step whose indexer is absent and which the configuration forbids
// installing is marked ProvisionRefused, so `indexers install` can fail with
// the reason instead of reporting a skip and exiting 0. Prompt and auto leave
// it unmarked: the install is still possible.
func TestPlanMarksProvisionRefused(t *testing.T) {
	files := map[string]string{"pyproject.toml": "", "a.py": "x = 1\n"}
	for _, tc := range []struct {
		name   string
		mutate func(*config.Config)
		want   bool
	}{
		{"never", func(c *config.Config) { c.ProvisionPolicy = config.ProvisionNever }, true},
		{"restricted", func(c *config.Config) { c.Restrictions.DownloadsForbiddenBy = "user config" }, true},
		{"prompt", func(c *config.Config) { c.ProvisionPolicy = config.ProvisionPrompt }, false},
		{"auto", func(c *config.Config) { c.ProvisionPolicy = config.ProvisionAuto }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := offlinePlan(t, files, tc.mutate, "node")
			found := false
			for _, s := range plan.Steps {
				if s.Project.Language != LangPython {
					continue
				}
				found = true
				if s.ProvisionRefused != tc.want {
					t.Fatalf("ProvisionRefused = %t, want %t (reason %q)", s.ProvisionRefused, tc.want, s.Reason)
				}
			}
			if !found {
				t.Fatal("no Python step planned")
			}
		})
	}
}

// The download observer sees every download the package asks for, before the
// download package refuses it.
func TestDownloadObserverSeesRefusedDownloads(t *testing.T) {
	t.Setenv(download.OfflineEnv, "1")
	var seen []string
	restore := SetDownloadObserver(func(u string) { seen = append(seen, u) })
	defer restore()
	p := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto}
	err := p.fetchVerified(context.Background(), "https://example.invalid/x", "00", t.TempDir()+"/x", 0o600, "x")
	if err == nil || len(seen) != 1 || seen[0] != "https://example.invalid/x" {
		t.Fatalf("err %v, seen %v", err, seen)
	}
	restore()
	_ = p.fetchVerified(context.Background(), "https://example.invalid/y", "00", t.TempDir()+"/y", 0o600, "y")
	if len(seen) != 1 {
		t.Fatalf("observer still called after restore: %v", seen)
	}
}
