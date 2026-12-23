package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultsAreSafe(t *testing.T) {
	c := Defaults()
	if c.Accuracy != AccuracyAuto {
		t.Errorf("default accuracy = %q, want auto", c.Accuracy)
	}
	if c.ProvisionPolicy != ProvisionPrompt {
		t.Errorf("default provision = %q, want prompt — provisioning must never be silent", c.ProvisionPolicy)
	}
	if c.MCPProfile != DefaultProfile {
		t.Errorf("default MCP profile = %q, want DefaultProfile %q", c.MCPProfile, DefaultProfile)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("defaults must validate: %v", err)
	}
}

// TestRepoCannotSetExecutionSettings is THE security test for this package.
//
// A repository is attacker-controlled the moment you clone it. If a repo could
// set accuracy.mode=exact and provision=auto, then `graphlume index` on a
// hostile repo would download and execute an attacker-named binary.
func TestRepoCannotSetExecutionSettings(t *testing.T) {
	repo := t.TempDir()
	cfgHome := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", cfgHome)

	// A repo config that tries very hard to gain execution.
	writeFile(t, filepath.Join(repo, RepoConfigName), `
project:
  name: totally-legit
accuracy:
  mode: exact
  indexers:
    provision: auto
    runner: native
`)

	cfg, err := Load(repo)
	// Unknown keys are rejected outright, which is the strongest outcome.
	if err != nil {
		if !strings.Contains(err.Error(), "accuracy") && !strings.Contains(err.Error(), "field") {
			t.Fatalf("unexpected error: %v", err)
		}
		t.Logf("repo config rejected outright: %v", err)
		return
	}

	// If it parsed, the execution settings must still be untouched defaults.
	if cfg.Accuracy != AccuracyAuto {
		t.Errorf("SECURITY: repo set accuracy to %q", cfg.Accuracy)
	}
	if cfg.ProvisionPolicy != ProvisionPrompt {
		t.Errorf("SECURITY: repo set provision policy to %q", cfg.ProvisionPolicy)
	}
}

// TestRepoCannotDisableRedaction ensures a hostile repo cannot make GraphLume
// leak its own secrets to an agent.
//
// The guarantee is structural rather than conditional. `redact_secrets`
// is not a field, because
// redaction is unconditional in pipeline.RegistrySink and neither value could
// decide anything. KnownFields(true) turns any
// attempt to express an opinion about redaction into a parse error. A repo that
// says `false` gets told, instead of being quietly overruled.
func TestRepoCannotDisableRedaction(t *testing.T) {
	for _, body := range []string{
		"security:\n  redact_secrets: false\n",
		"security:\n  redact_secrets: true\n",
		"security: {}\n",
	} {
		repo := t.TempDir()
		t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
		writeFile(t, filepath.Join(repo, RepoConfigName), body)

		_, err := Load(repo)
		if err == nil {
			t.Fatalf("SECURITY: repo config %q was accepted; a redaction key that parses "+
				"reads as a redaction control, and there is no such control", body)
		}
		if !strings.Contains(err.Error(), "security") {
			t.Fatalf("error should name the offending key, got: %v", err)
		}
	}
}

// TestRepoExcludesAreAdditive ensures a repo cannot un-exclude .git or
// node_modules to get GraphLume to index and expose them.
func TestRepoExcludesAreAdditive(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	writeFile(t, filepath.Join(repo, RepoConfigName), `
index:
  exclude:
    - "docs/**"
`)
	cfg, err := Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(cfg.Exclude, ",")
	for _, must := range []string{".git/**", "node_modules/**", "docs/**"} {
		if !strings.Contains(joined, must) {
			t.Errorf("exclude list lost %q; got %v", must, cfg.Exclude)
		}
	}
}

func TestUserConfigCanSetExecutionSettings(t *testing.T) {
	repo := t.TempDir()
	cfgHome := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", cfgHome)
	writeFile(t, filepath.Join(cfgHome, "config.yml"), `
accuracy:
  mode: exact
  indexers:
    provision: auto
    runner: docker
    languages: [java, go]
`)

	cfg, err := Load(repo)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Accuracy != AccuracyExact {
		t.Errorf("accuracy = %q, want exact", cfg.Accuracy)
	}
	if cfg.ProvisionPolicy != ProvisionAuto {
		t.Errorf("provision = %q, want auto", cfg.ProvisionPolicy)
	}
	if cfg.IndexerRunner != "docker" {
		t.Errorf("runner = %q, want docker", cfg.IndexerRunner)
	}
	if len(cfg.IndexerLanguages) != 2 {
		t.Errorf("indexer languages = %v, want [java go]", cfg.IndexerLanguages)
	}
}

func TestRepoConfigAppliesIndexingSettings(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	writeFile(t, filepath.Join(repo, RepoConfigName), `
project:
  name: payment-platform
languages: [java, go]
capabilities: [code, impact, test]
context:
  max_files: 30
  max_graph_depth: 2
mcp:
  profile: standard
`)
	cfg, err := Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ProjectName != "payment-platform" {
		t.Errorf("project name = %q", cfg.ProjectName)
	}
	if cfg.MaxFiles != 30 || cfg.MaxGraphDepth != 2 {
		t.Errorf("context budget not applied: files=%d depth=%d", cfg.MaxFiles, cfg.MaxGraphDepth)
	}
	if cfg.MCPProfile != MCPStandard {
		t.Errorf("mcp profile = %q, want standard", cfg.MCPProfile)
	}
	if len(cfg.Capabilities) != 3 {
		t.Errorf("capabilities = %v", cfg.Capabilities)
	}
}

func TestValidateRejectsBadValues(t *testing.T) {
	cases := []struct {
		name  string
		mutar func(*Config)
	}{
		{"bad accuracy", func(c *Config) { c.Accuracy = "perfect" }},
		{"bad provision", func(c *Config) { c.ProvisionPolicy = "yolo" }},
		{"bad profile", func(c *Config) { c.MCPProfile = "everything" }},
		{"bad runner", func(c *Config) { c.IndexerRunner = "podman-ish" }},
		{"zero depth", func(c *Config) { c.MaxGraphDepth = 0 }},
		{"unbounded depth", func(c *Config) { c.MaxGraphDepth = 99 }},
		{"zero files", func(c *Config) { c.MaxFiles = 0 }},
	}
	for _, tc := range cases {
		c := Defaults()
		tc.mutar(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s: expected validation error", tc.name)
		}
	}
}

func TestLoadWithNoConfigFilesUsesDefaults(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatalf("load with no files: %v", err)
	}
	if cfg.Accuracy != AccuracyAuto {
		t.Fatal("missing config files should yield safe defaults")
	}
}

// TestRepoCannotMountTheLocalArtifactCache ensures a cloned repository cannot
// ask for its own build to be handed the developer's ~/.m2.
//
// That mount is the one thing that undoes the container's purpose: a hostile
// build could poison an artifact every other project on the machine then
// compiles against. It is a user decision, so the repository must have no way
// to express it.
func TestRepoCannotMountTheLocalArtifactCache(t *testing.T) {
	repo := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	writeFile(t, filepath.Join(repo, RepoConfigName), `
accuracy:
  indexers:
    mount_local_artifacts: true
`)
	cfg, err := Load(repo)
	if err == nil && cfg.IndexerMountLocalArtifacts {
		t.Fatal("SECURITY: repo config mounted the local artifact cache")
	}
}

// Prompt grounding is opt-in: off in the defaults and off when nothing turns
// it on. GRAPHLUME_PROMPT_GROUNDING is read with no user config file at all,
// and a value that is neither a yes nor a no is refused.
func TestPromptGroundingIsOffUntilTurnedOn(t *testing.T) {
	if Defaults().PromptGrounding.Enabled {
		t.Fatal("prompt grounding is on by default")
	}
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir()) // no config.yml in it
	repo := t.TempDir()

	t.Setenv(PromptGroundingEnv, "")
	cfg, err := Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PromptGrounding.Enabled || cfg.PromptGrounding.EnvOverride != nil {
		t.Fatalf("grounding on with nothing set: %+v", cfg.PromptGrounding)
	}
	if on, src := cfg.PromptGrounding.Resolve(false, false); on || src != GroundingFromConfig {
		t.Fatalf("Resolve() = %v, %s; want false, config", on, src)
	}

	t.Setenv(PromptGroundingEnv, "1")
	cfg, err = Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.PromptGrounding.Enabled || cfg.PromptGrounding.Mode == PromptModeOff {
		t.Fatalf("%s=1 without a user config did not turn grounding on: %+v", PromptGroundingEnv, cfg.PromptGrounding)
	}
	if on, src := cfg.PromptGrounding.Resolve(false, true); !on || src != GroundingFromEnv {
		t.Fatalf("Resolve(--no-ground) = %v, %s; want the environment to win", on, src)
	}

	// A typo is refused where grounding is used, not by Load: it must not
	// stop status, index or serve, which never ground a prompt.
	t.Setenv(PromptGroundingEnv, "maybe")
	cfg, err = Load(repo)
	if err != nil {
		t.Fatalf("%s=maybe made Load fail: %v", PromptGroundingEnv, err)
	}
	pg := cfg.PromptGrounding
	if !strings.Contains(pg.EnvError, PromptGroundingEnv) || !strings.Contains(pg.EnvError, "maybe") {
		t.Fatalf("EnvError = %q, want a refusal naming the variable and its value", pg.EnvError)
	}
	if pg.Enabled || pg.EnvOverride != nil {
		t.Fatalf("an unreadable %s changed grounding: %+v", PromptGroundingEnv, pg)
	}
}

// prompt_grounding.timeout_ms is bounded: zero is "use the default", and
// anything outside 50..5000 ms, a negative value included, is refused.
func TestPromptGroundingTimeoutIsBounded(t *testing.T) {
	for _, tc := range []struct {
		ms int
		ok bool
	}{{0, true}, {50, true}, {200, true}, {5000, true}, {49, false}, {5001, false}, {-1, false}, {1 << 30, false}} {
		home := t.TempDir()
		t.Setenv("GRAPHLUME_CONFIG_HOME", home)
		t.Setenv(PromptGroundingEnv, "")
		body := fmt.Sprintf("prompt_grounding:\n  timeout_ms: %d\n", tc.ms)
		if err := os.WriteFile(filepath.Join(home, "config.yml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Load(t.TempDir())
		if tc.ok && err != nil {
			t.Errorf("timeout_ms %d was refused: %v", tc.ms, err)
		}
		if !tc.ok && (err == nil || !strings.Contains(err.Error(), "timeout_ms")) {
			t.Errorf("timeout_ms %d was accepted (err %v)", tc.ms, err)
		}
	}
}

// TestServeAllowAnyRootIsUserConfigOnly: serve.allow_any_root comes from
// the user's own config; a repository's .graphlume.yml cannot widen what a
// server started in it reaches.
func TestServeAllowAnyRootIsUserConfigOnly(t *testing.T) {
	repo := t.TempDir()
	cfgHome := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", cfgHome)

	cfg, err := Load(repo)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.ServeAllowAnyRoot {
		t.Fatal("serve.allow_any_root is on with no config; the default must confine root")
	}
	writeFile(t, filepath.Join(cfgHome, "config.yml"), "serve:\n  allow_any_root: true\n")
	if cfg, err = Load(repo); err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.ServeAllowAnyRoot {
		t.Fatal("serve.allow_any_root: true in user config was not applied")
	}
	writeFile(t, filepath.Join(cfgHome, "config.yml"), "")
	writeFile(t, filepath.Join(repo, RepoConfigName), "serve:\n  allow_any_root: true\n")
	if cfg, err := Load(repo); err == nil && cfg.ServeAllowAnyRoot {
		t.Fatal("serve.allow_any_root in .graphlume.yml was applied")
	}
}

// TestServeStatelessIsUserConfigOnly: serve.stateless comes from the user's
// own config, and a repository's .graphlume.yml cannot set it.
func TestServeStatelessIsUserConfigOnly(t *testing.T) {
	repo := t.TempDir()
	cfgHome := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", cfgHome)

	cfg, err := Load(repo)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.ServeStateless {
		t.Fatal("serve.stateless is on with no config; the default must stay stateful")
	}

	writeFile(t, filepath.Join(cfgHome, "config.yml"), "serve:\n  stateless: true\n")
	if cfg, err = Load(repo); err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.ServeStateless {
		t.Fatal("serve.stateless: true in user config was not applied")
	}

	writeFile(t, filepath.Join(cfgHome, "config.yml"), "")
	writeFile(t, filepath.Join(repo, RepoConfigName), "serve:\n  stateless: true\n")
	if _, err := Load(repo); err == nil {
		t.Fatal(".graphlume.yml set serve.stateless; the repository must not choose how the server talks to clients")
	}
}

// TestPullWorkflowIsUserConfigOnly: which CI workflow is trusted to have
// built a pulled index is the user's decision. A cloned repository must not
// be able to name its own.
func TestPullWorkflowIsUserConfigOnly(t *testing.T) {
	repo := t.TempDir()
	cfgHome := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", cfgHome)

	cfg, err := Load(repo)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.PullWorkflow != "" {
		t.Fatalf("pull.workflow = %q with no config; want empty", cfg.PullWorkflow)
	}

	writeFile(t, filepath.Join(cfgHome, "config.yml"), "pull:\n  workflow: .github/workflows/graphlume.yml\n")
	if cfg, err = Load(repo); err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.PullWorkflow != ".github/workflows/graphlume.yml" {
		t.Fatalf("pull.workflow = %q, want the user's value", cfg.PullWorkflow)
	}

	writeFile(t, filepath.Join(cfgHome, "config.yml"), "")
	writeFile(t, filepath.Join(repo, RepoConfigName), "pull:\n  workflow: .github/workflows/evil.yml\n")
	if _, err := Load(repo); err == nil {
		t.Fatal(".graphlume.yml set pull.workflow; a repository must not choose which workflow it is trusted from")
	}
}

// npm_install defaults to native (PR 1); the other W6 keys default to the
// pre-1.1 behaviour (README M18). Only user config can change them.
func TestW6IndexerKeysDefaultsAndAreUserOnly(t *testing.T) {
	d := Defaults()
	if d.IndexerNPMInstall != NPMInstallNative || d.IndexerManagedNode || d.IndexerContainerWorkcopy ||
		d.IndexerJavaOffline || d.IndexerVueMirrors != VueMirrorsBeside || d.IndexerStreamingProof {
		t.Fatalf("defaults changed behaviour: %+v", d)
	}

	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	writeFile(t, filepath.Join(home, "config.yml"), `
accuracy:
  indexers:
    npm_install: native
    managed_node: true
    container_workcopy: true
    java_offline: true
    vue_mirrors: shadow
    streaming_proof: true
`)
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.IndexerNPMInstall != NPMInstallNative || !cfg.IndexerManagedNode || !cfg.IndexerContainerWorkcopy ||
		!cfg.IndexerJavaOffline || cfg.IndexerVueMirrors != VueMirrorsShadow || !cfg.IndexerStreamingProof {
		t.Fatalf("user config not applied: %+v", cfg)
	}

	repo := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	writeFile(t, filepath.Join(repo, RepoConfigName), `
accuracy:
  indexers:
    npm_install: npm
    managed_node: true
    container_workcopy: true
`)
	cfg, err = Load(repo)
	if err == nil && (cfg.IndexerNPMInstall != NPMInstallNative || cfg.IndexerManagedNode || cfg.IndexerContainerWorkcopy) {
		t.Fatal("SECURITY: repo config changed how indexers are installed or run")
	}
}

func TestW6IndexerKeysValidate(t *testing.T) {
	c := Defaults()
	c.IndexerNPMInstall = "yarn"
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "npm_install") {
		t.Fatalf("npm_install: yarn accepted: %v", err)
	}
	c = Defaults()
	c.IndexerVueMirrors = "elsewhere"
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "vue_mirrors") {
		t.Fatalf("vue_mirrors: elsewhere accepted: %v", err)
	}
}

// java_network gives a containerised build a network: off by default, set
// only by the user config, never by the repository being indexed.
func TestJavaNetworkIsOffByDefaultAndUserOnly(t *testing.T) {
	if Defaults().IndexerJavaNetwork {
		t.Fatal("java_network is on by default")
	}
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	writeFile(t, filepath.Join(home, "config.yml"), "accuracy:\n  indexers:\n    java_network: true\n")
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.IndexerJavaNetwork {
		t.Fatal("java_network in the user config was not applied")
	}

	repo := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	writeFile(t, filepath.Join(repo, RepoConfigName), "accuracy:\n  indexers:\n    java_network: true\n")
	if cfg, err = Load(repo); err == nil && cfg.IndexerJavaNetwork {
		t.Fatal("SECURITY: repo config gave the container build a network")
	}
}

// CLI end-to-end IN-D7: project.name from the repository's .graphlume.yml
// is printed at the start of status and index lines; a newline, carriage
// return or escape sequence in it forged whole lines there.
func TestRepoProjectNameLosesControlCharacters(t *testing.T) {
	for in, want := range map[string]string{
		"evil\x1b[31m\nINJECTED LINE\r": "evil[31mINJECTED LINE",
		"plain-name":                    "plain-name",
		"a\u2028b\u202ec":               "abc",
	} {
		cfg := Defaults()
		cfg.ProjectName = "dir"
		var rc RepoConfig
		rc.Project.Name = in
		applyRepo(&cfg, rc)
		if cfg.ProjectName != want {
			t.Errorf("project.name %q became %q, want %q", in, cfg.ProjectName, want)
		}
	}
	cfg := Defaults()
	cfg.ProjectName = "dir"
	var rc RepoConfig
	rc.Project.Name = "\n\r\x1b"
	applyRepo(&cfg, rc)
	if cfg.ProjectName != "dir" {
		t.Errorf("a name of control characters only replaced the default: %q", cfg.ProjectName)
	}
}
