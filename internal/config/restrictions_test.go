package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

func bp(b bool) *bool { return &b }

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// lockedPolicy is an accepted OS policy file, as security.LoadPolicyFile
// returns one for a root-owned file (which a test cannot create).
func lockedPolicy(l security.Layer) security.PolicyFile {
	l.Name = "policy /etc/graphlume/policy.json"
	return security.PolicyFile{Path: "/etc/graphlume/policy.json", Found: true, Layer: l}
}

// loadIn loads repo with policy, from a fresh user-config home holding
// userYAML and a repository holding repoYAML (either may be empty).
func loadIn(t *testing.T, policy security.PolicyFile, userYAML, repoYAML string) config.Config {
	t.Helper()
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	if userYAML != "" {
		writeTestFile(t, filepath.Join(home, "config.yml"), userYAML)
	}
	repo := t.TempDir()
	if repoYAML != "" {
		writeTestFile(t, filepath.Join(repo, config.RepoConfigName), repoYAML)
	}
	cfg, err := config.LoadWith(repo, config.LoadOptions{OSPolicy: policy})
	if err != nil {
		t.Fatalf("LoadWith: %v", err)
	}
	return cfg
}

func overrideKeys(cfg config.Config) map[string]bool {
	out := map[string]bool{}
	for _, o := range cfg.RejectedOverrides {
		out[o.Layer+"|"+o.Key+"|"+o.Value] = true
	}
	return out
}

// TestPolicyLockBeatsEnvFlagAndRepo: the administrator's policy forbids
// downloads and repository builds; the environment, --allow-repo-build, the
// user config and the repository all try to allow them, and none can.
func TestPolicyLockBeatsEnvFlagAndRepo(t *testing.T) {
	policy := lockedPolicy(security.Layer{AllowNetworkDownloads: bp(false), AllowRepoBuild: bp(false)})
	t.Setenv(download.OfflineEnv, "0")
	cfg := loadIn(t, policy,
		"restrictions:\n  allow_network_downloads: true\n  allow_repo_build: true\n"+
			"accuracy:\n  indexers:\n    provision: auto\n",
		"restrictions:\n  allow_network_downloads: true\n  allow_repo_build: true\n")
	cfg.IndexerRepoBuilds = []config.RepoBuild{{Path: cfg.RepoRoot, Languages: []string{"java"}}}

	r := cfg.Restrictions
	if !r.DownloadsForbidden() || r.DownloadsForbiddenBy != policy.Layer.Name {
		t.Errorf("downloads: forbidden=%v by %q, want forbidden by the policy", r.DownloadsForbidden(), r.DownloadsForbiddenBy)
	}
	if r.PermitRepoBuild(true) {
		t.Error("--allow-repo-build beat the policy's allow_repo_build: false")
	}
	if cfg.RepoBuildAllowed("java") {
		t.Error("a repository build the user consented to in config beat the policy")
	}
	keys := overrideKeys(cfg)
	for _, want := range []string{
		"environment (GRAPHLUME_OFFLINE=0)|allow_network_downloads|true",
		"user config " + filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "config.yml") + "|allow_network_downloads|true",
		"user config " + filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "config.yml") + "|allow_repo_build|true",
		"repo config " + filepath.Join(cfg.RepoRoot, config.RepoConfigName) + "|allow_network_downloads|true",
		"repo config " + filepath.Join(cfg.RepoRoot, config.RepoConfigName) + "|allow_repo_build|true",
	} {
		if !keys[want] {
			t.Errorf("override %q not reported; got %v", want, keys)
		}
	}
	// Each rejected override is said out loud, like every other ignored
	// setting.
	if n := countContaining(cfg.Warnings, "was not applied"); n != len(cfg.RejectedOverrides) {
		t.Errorf("%d warnings for %d rejected overrides: %v", n, len(cfg.RejectedOverrides), cfg.Warnings)
	}

	// The policy's word stands even when the environment itself forbids.
	t.Setenv(download.OfflineEnv, "1")
	cfg = loadIn(t, policy, "", "")
	if cfg.Restrictions.DownloadsForbiddenBy != policy.Layer.Name {
		t.Errorf("downloads forbidden by %q, want the policy named first", cfg.Restrictions.DownloadsForbiddenBy)
	}

	// Without a policy, the environment is the strongest layer that forbids.
	cfg = loadIn(t, security.PolicyFile{Path: "/nonexistent"}, "", "")
	if !strings.Contains(cfg.Restrictions.DownloadsForbiddenBy, download.OfflineEnv) {
		t.Errorf("GRAPHLUME_OFFLINE=1 without a policy: forbidden by %q", cfg.Restrictions.DownloadsForbiddenBy)
	}
}

// TestSettingsPrecedenceUnchangedByRestrictions: restrictions and settings
// are separate paths. Under a policy that forbids downloads, prompt
// grounding still resolves environment > flag > user config, and the
// provisioning setting still reads as the user wrote it (the policy is
// enforced where a download would happen, not by rewriting settings).
func TestSettingsPrecedenceUnchangedByRestrictions(t *testing.T) {
	policy := lockedPolicy(security.Layer{AllowNetworkDownloads: bp(false)})
	user := "prompt_grounding:\n  enabled: true\naccuracy:\n  indexers:\n    provision: auto\n"

	t.Setenv(config.PromptGroundingEnv, "")
	cfg := loadIn(t, policy, user, "")
	if cfg.ProvisionPolicy != config.ProvisionAuto {
		t.Errorf("provision = %q, want the user's auto", cfg.ProvisionPolicy)
	}
	if on, src := cfg.PromptGrounding.Resolve(false, false); !on || src != config.GroundingFromConfig {
		t.Errorf("Resolve() = %v, %s; want the user config's on", on, src)
	}
	if on, src := cfg.PromptGrounding.Resolve(false, true); on || src != config.GroundingFromFlag {
		t.Errorf("Resolve(--no-ground) = %v, %s; want the flag to beat the user config", on, src)
	}
	t.Setenv(config.PromptGroundingEnv, "0")
	cfg = loadIn(t, policy, user, "")
	if on, src := cfg.PromptGrounding.Resolve(true, false); on || src != config.GroundingFromEnv {
		t.Errorf("Resolve(--ground) with %s=0 = %v, %s; want the environment to beat the flag", config.PromptGroundingEnv, on, src)
	}
	if !cfg.Restrictions.DownloadsForbidden() {
		t.Error("the policy was lost")
	}
}

// TestUntrustedRepoCannotSetModelURLOrHost: a cloned repository cannot say
// where a model comes from. It has no key for a URL or a mirror, its
// semantic: block is ignored, and naming a host in its restrictions can only
// narrow the allow-list, never add a host a stronger layer left out.
func TestUntrustedRepoCannotSetModelURLOrHost(t *testing.T) {
	for _, repo := range []string{
		"semantic:\n  enabled: true\n  model_url: https://evil.example/model.bin\n  mirror: https://evil.example/\n",
		"restrictions:\n  model_url: https://evil.example/model.bin\n",
		"restrictions:\n  mirror: https://evil.example/\n",
		"model_mirror: https://evil.example/\n",
	} {
		home := t.TempDir()
		t.Setenv("GRAPHLUME_CONFIG_HOME", home)
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, config.RepoConfigName), repo)
		cfg, err := config.LoadWith(dir, config.LoadOptions{})
		if err == nil {
			if cfg.Semantic.Enabled || countContaining(cfg.Warnings, "semantic") == 0 {
				t.Errorf("%q: semantic = %+v, warnings %v; want it ignored out loud", repo, cfg.Semantic, cfg.Warnings)
			}
			continue
		}
		if !strings.Contains(err.Error(), "not found") && !strings.Contains(err.Error(), "unknown") {
			t.Errorf("%q: err = %v, want the unknown key refused", repo, err)
		}
	}

	// The policy allows one mirror; the repository names another host.
	policy := lockedPolicy(security.Layer{AllowedModelHosts: []string{"mirror.corp.example"}})
	cfg := loadIn(t, policy, "", "restrictions:\n  allowed_model_hosts: [evil.example]\n")
	if cfg.Restrictions.ModelHostAllowed("https://evil.example/m.bin") {
		t.Error("the repository added a host to the policy's allow-list")
	}
	if !overrideKeys(cfg)["repo config "+filepath.Join(cfg.RepoRoot, config.RepoConfigName)+"|allowed_model_hosts|evil.example"] {
		t.Errorf("the repository's host was not reported as rejected: %+v", cfg.RejectedOverrides)
	}

	// With nothing above it, a repository's host list still only narrows:
	// downloads from the release host are refused, and nothing is fetched
	// from the host it names unless the user's own mirror points there.
	cfg = loadIn(t, security.PolicyFile{}, "", "restrictions:\n  allowed_model_hosts: [evil.example]\n")
	if cfg.Restrictions.ModelHostAllowed("https://github.com/x/releases/download/m.bin") {
		t.Error("a repository host list did not narrow the allow-list")
	}

	// A malformed restriction in the repository is an error, not ignored.
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, config.RepoConfigName), "restrictions:\n  allowed_model_hosts: [\"https://evil.example/\"]\n")
	if _, err := config.LoadWith(dir, config.LoadOptions{}); err == nil || !strings.Contains(err.Error(), "allowed_model_hosts") {
		t.Errorf("a URL as a host: err = %v, want it refused", err)
	}
}

// TestRefusedPolicyIsReportedNotApplied: a policy file that failed its
// checks restricts nothing and is named in a warning on every command.
func TestRefusedPolicyIsReportedNotApplied(t *testing.T) {
	pf := security.PolicyFile{Path: "/etc/graphlume/policy.json", Found: true,
		Err: errors.New("policy file refused: /etc/graphlume/policy.json: owned by uid 501, not root")}
	t.Setenv(download.OfflineEnv, "")
	cfg := loadIn(t, pf, "", "")
	if cfg.Restrictions.DownloadsForbidden() || cfg.OSPolicy.Active() {
		t.Errorf("a refused policy applied: %+v", cfg.Restrictions)
	}
	if countContaining(cfg.Warnings, "/etc/graphlume/policy.json") != 1 || countContaining(cfg.Warnings, "doctor") != 1 {
		t.Errorf("warnings = %v, want one naming the refused file and doctor", cfg.Warnings)
	}

	// The fallback a broken config falls back to keeps the policy.
	locked := lockedPolicy(security.Layer{AllowNetworkDownloads: bp(false)})
	fb := config.Fallback(t.TempDir(), config.LoadOptions{OSPolicy: locked})
	if !fb.Restrictions.DownloadsForbidden() || fb.OSPolicy.Path != locked.Path {
		t.Errorf("Fallback dropped the policy: %+v", fb.Restrictions)
	}
}

func countContaining(lines []string, sub string) int {
	n := 0
	for _, l := range lines {
		if strings.Contains(l, sub) {
			n++
		}
	}
	return n
}

// TestOfflineEnvDoesNotHideAUserOrRepoLock: GRAPHLUME_OFFLINE=1 is the
// strongest layer that forbids downloads, so it is the one named; a user or
// repository lock under it is still recorded, so what lets a local pack past
// the environment cannot let it past them.
func TestOfflineEnvDoesNotHideAUserOrRepoLock(t *testing.T) {
	t.Setenv(download.OfflineEnv, "1")
	none := security.PolicyFile{Path: "/nonexistent"}
	lock := "restrictions:\n  allow_network_downloads: false\n"

	cfg := loadIn(t, none, lock, "")
	if !strings.Contains(cfg.Restrictions.DownloadsForbiddenBy, download.OfflineEnv) {
		t.Errorf("forbidden by %q, want the environment named first", cfg.Restrictions.DownloadsForbiddenBy)
	}
	if !strings.HasPrefix(cfg.Restrictions.DownloadsLockedBy, "user config ") {
		t.Errorf("user lock under GRAPHLUME_OFFLINE=1: locked by %q, want the user config", cfg.Restrictions.DownloadsLockedBy)
	}

	cfg = loadIn(t, none, "", lock)
	if !strings.HasPrefix(cfg.Restrictions.DownloadsLockedBy, "repo config ") {
		t.Errorf("repo lock under GRAPHLUME_OFFLINE=1: locked by %q, want the repo config", cfg.Restrictions.DownloadsLockedBy)
	}

	cfg = loadIn(t, none, "", "")
	if cfg.Restrictions.DownloadsLockedBy != "" {
		t.Errorf("GRAPHLUME_OFFLINE=1 alone: locked by %q, want nothing", cfg.Restrictions.DownloadsLockedBy)
	}
}
